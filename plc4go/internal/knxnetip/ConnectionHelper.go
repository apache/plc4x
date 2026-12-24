/*
 * Licensed to the Apache Software Foundation (ASF) under one
 * or more contributor license agreements.  See the NOTICE file
 * distributed with this work for additional information
 * regarding copyright ownership.  The ASF licenses this file
 * to you under the Apache License, Version 2.0 (the
 * "License"); you may not use this file except in compliance
 * with the License.  You may obtain a copy of the License at
 *
 *   https://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing,
 * software distributed under the License is distributed on an
 * "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
 * KIND, either express or implied.  See the License for the
 * specific language governing permissions and limitations
 * under the License.
 */

package knxnetip

import (
	"context"
	"fmt"
	"math"
	"net"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	driverModel "github.com/apache/plc4x/plc4go/protocols/knxnetip/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/transports/udp"
)

///////////////////////////////////////////////////////////////////////////////////////////////////////
// Internal helper functions
///////////////////////////////////////////////////////////////////////////////////////////////////////

// interceptIncomingMessage is called by the codec for every frame which arrives.
//
// The keepalive ticker is deliberately NOT reset here: the KNXnet/IP heartbeat has to
// run at a fixed interval, independent of the traffic on the bus. Resetting it on every
// incoming frame means that on any installation with group telegrams more often than
// every 60s the ConnectionStateRequest would never be sent at all and the gateway would
// drop the tunnel after 120s.
// (Java: KnxNetIpConnection uses scheduleAtFixedRate with a fixed heartbeat interval)
func (m *Connection) interceptIncomingMessage(spi.Message) {
	m.resetTimeout()
}

func (m *Connection) castIpToKnxAddress(ip net.IP) driverModel.IPAddress {
	return driverModel.NewIPAddress(ip[len(ip)-4:])
}

func (m *Connection) handleIncomingTunnelingRequest(ctx context.Context, tunnelingRequest driverModel.TunnelingRequest) {
	lDataInd, ok := tunnelingRequest.GetCemi().(driverModel.LDataInd)
	if !ok {
		return
	}
	dataFrame, ok := lDataInd.GetDataFrame().(driverModel.LDataExtended)
	if !ok {
		m.log.Info().Msg("Unknown unhandled message.")
		return
	}
	switch apdu := dataFrame.GetApdu().(type) {
	case driverModel.ApduDataContainer:
		switch dataApdu := apdu.GetDataApdu().(type) {
		case driverModel.ApduDataGroupValueWrite:
			destinationAddress := dataFrame.GetDestinationAddress()
			if destinationAddress == nil {
				return
			}
			var payload []byte
			// int 6 in the mspec: the read buffer sign-extends it, the payload wants the 6 bits only.
			payload = append(payload, byte(dataApdu.GetDataFirstByte())&0x3F)
			payload = append(payload, dataApdu.GetData()...)

			// Update the value cache and enqueue onto the serial consumer worker synchronously
			// to preserve telegram arrival order without spawning a goroutine per telegram.
			changed := m.updateValueCache(destinationAddress, payload)
			if subscribers := m.getSubscribers(); len(subscribers) > 0 {
				m.dispatchSubscribers(ctx, subscribers, destinationAddress, payload, changed)
			}
		default:
			// A T_Data_Connected to us (numbered data, on a transport layer connection)
			// has to be acknowledged, also one nobody waits for, e.g. a response the
			// device repeats because our T_ACK got lost. Nothing else is acknowledged:
			// not a T_Data_Individual, and not a group telegram (KNX 3/3/4).
			if dataFrame.GetGroupAddress() || !apdu.GetNumbered() {
				return
			}
			m.startWorker(func() {
				defer func() {
					if err := recover(); err != nil {
						m.log.Error().
							Str("stack", string(debug.Stack())).
							Interface("err", err).
							Msg("panic-ed")
					}
				}()
				ctxForModel := options.GetLoggerContextForModel(ctx, m.log, options.WithPassLoggerToModel(m.passLogToModel))
				targetAddress := ByteArrayToKnxAddress(ctxForModel, dataFrame.GetDestinationAddress())
				if knxAddressEqual(targetAddress, m.ClientKnxAddress) {
					m.log.Info().Msg("Acknowleding an unhandled data message.")
					_ = m.sendDeviceAck(ctx, dataFrame.GetSourceAddress(), dataFrame.GetApdu().GetCounter(), func(err error) {})
				}
			})
		}
	case driverModel.ApduControlContainer:
		// Control PDUs (T_Connect, T_Disconnect, T_ACK, T_NAK) are never acknowledged:
		// a T_ACK answering the device's T_ACK would acknowledge a response it may not
		// even have sent yet.
	}
}

func (m *Connection) updateValueCache(destinationAddress []byte, payload []byte) bool {
	addressData := uint16(destinationAddress[0])<<8 | (uint16(destinationAddress[1]) & 0xFF)

	m.valueCacheMutex.RLock()
	val, ok := m.valueCache[addressData]
	m.valueCacheMutex.RUnlock()
	if !ok || !m.sliceEqual(val, payload) {
		m.valueCacheMutex.Lock()
		m.valueCache[addressData] = payload
		m.valueCacheMutex.Unlock()
		return true
	}
	return false
}

const consumerQueueSize = 256

// dispatchSubscribers enqueues a group-value change onto the single serial subscription consumer
// worker off m.wg so events arrive in order without unbounded per-telegram goroutines, and so a
// consumer calling Connection.Close() never deadlocks waiting for itself.
func (m *Connection) dispatchSubscribers(ctx context.Context, subscribers []*Subscriber, destinationAddress []byte, payload []byte, changed bool) {
	m.consumerMu.Lock()
	defer m.consumerMu.Unlock()
	if m.consumerClosed {
		return
	}
	if m.consumerSession == nil {
		session := &consumerSession{
			queue: make(chan subscriberDelivery, consumerQueueSize),
			stop:  make(chan struct{}),
		}
		m.consumerSession = session
		m.consumerWg.Go(func() {
			m.runConsumerLoop(session)
		})
	}
	select {
	case m.consumerSession.queue <- subscriberDelivery{
		ctx:                ctx,
		subscribers:        subscribers,
		destinationAddress: destinationAddress,
		payload:            payload,
		changed:            changed,
	}:
	default:
		m.log.Warn().Msg("Dropping subscription event: consumer queue full")
	}
}

func (m *Connection) runConsumerLoop(session *consumerSession) {
	for {
		select {
		case <-session.stop:
			return
		default:
		}
		select {
		case <-session.stop:
			return
		case delivery, ok := <-session.queue:
			if !ok {
				return
			}
			select {
			case <-session.stop:
				return
			default:
			}
			func() {
				defer func() {
					if err := recover(); err != nil {
						m.log.Error().
							Str("stack", string(debug.Stack())).
							Interface("err", err).
							Msg("panic-ed")
					}
				}()
				for _, subscriber := range delivery.subscribers {
					subscriber.handleValueChange(delivery.ctx, delivery.destinationAddress, delivery.payload, delivery.changed)
				}
			}()
		}
	}
}

// stopConsumerLoop closes the subscription delivery session so no further events are accepted and
// the serial consumer worker exits as soon as any currently executing consumer callback returns,
// discarding queued pre-close events even if Connect() later reopens the connection.
// Close() deliberately does not wait for consumerWg because a consumer may itself call Close().
func (m *Connection) stopConsumerLoop() {
	m.consumerMu.Lock()
	m.consumerClosed = true
	if m.consumerSession != nil {
		close(m.consumerSession.stop)
		close(m.consumerSession.queue)
		m.consumerSession = nil
	}
	m.consumerMu.Unlock()
}

func (m *Connection) handleValueCacheUpdate(ctx context.Context, destinationAddress []byte, payload []byte) {
	changed := m.updateValueCache(destinationAddress, payload)
	for _, subscriber := range m.getSubscribers() {
		subscriber.handleValueChange(ctx, destinationAddress, payload, changed)
	}
}

func (m *Connection) handleTimeout() {
	// If this is the first timeout in a sequence, start the timer.
	/*	if m.connectionTimeoutTimer == nil {
		m.connectionTimeoutTimer = time.NewTimer(m.connectionTtl)
			m.wg.Go(func() {
			<-m.connectionTimeoutTimer.C
			m.resetConnection()
		}()
	}*/
}

func (m *Connection) resetTimeout() {
	if m.connectionTimeoutTimer != nil {
		if !m.connectionTimeoutTimer.Stop() {
			select {
			case <-m.connectionTimeoutTimer.C:
			default:
			}
		}
		m.connectionTimeoutTimer = nil
	}
}

func (m *Connection) resetConnection() {
	m.log.Warn().Msg("Reset connection")
}

func (m *Connection) getGroupAddressNumLevels() uint8 {
	if val, ok := m.options["group-address-num-levels"]; ok {
		groupAddressNumLevels, err := strconv.ParseUint(val[0], 10, 8)
		if err == nil {
			return uint8(groupAddressNumLevels)
		}
	}
	// TODO: document magic number
	return 3
}

// getTunnelConnectionType evaluates the "connection-type" connection option and
// maps it to the KnxLayer used in the ConnectionRequest.
// (Java: KnxNetIpConfiguration#connectionType)
func (m *Connection) getTunnelConnectionType() driverModel.KnxLayer {
	if val, ok := m.options["connection-type"]; ok && len(val) > 0 {
		switch strings.ToUpper(strings.TrimSpace(val[0])) {
		case "LINK_LAYER", "TUNNEL_LINK_LAYER":
			return driverModel.KnxLayer_TUNNEL_LINK_LAYER
		case "RAW", "TUNNEL_RAW":
			return driverModel.KnxLayer_TUNNEL_RAW
		case "BUSMONITOR", "TUNNEL_BUSMONITOR":
			return driverModel.KnxLayer_TUNNEL_BUSMONITOR
		default:
			m.log.Warn().Str("connection-type", val[0]).Msg("Invalid value for connection-type, falling back to LINK_LAYER")
		}
	}
	return driverModel.KnxLayer_TUNNEL_LINK_LAYER
}

// getRequestTimeout evaluates the "request-timeout-ms" connection option (in
// milliseconds) which limits how long we wait for a gateway reply.
// (Java: KnxNetIpConfiguration#requestTimeout)
func (m *Connection) getRequestTimeout() time.Duration {
	if val, ok := m.options["request-timeout-ms"]; ok && len(val) > 0 {
		requestTimeout, err := strconv.ParseUint(val[0], 10, 32)
		if err == nil && requestTimeout > 0 {
			return time.Duration(requestTimeout) * time.Millisecond
		}
		m.log.Warn().Str("request-timeout-ms", val[0]).Msg("Invalid value for request-timeout-ms, falling back to the default")
	}
	return defaultRequestTimeout
}

// getNatMode evaluates the "nat-mode" connection option (KNX Standard 3/8/2 §5.2.3).
// When enabled, client HPAI endpoints carry 0.0.0.0:0 so the gateway routes replies
// to the UDP source endpoint of incoming datagrams rather than the client's local
// address behind NAT. When specified multiple times, the last value wins.
func (m *Connection) getNatMode() bool {
	if val, ok := m.options["nat-mode"]; ok && len(val) > 0 {
		raw := val[len(val)-1]
		natMode, err := strconv.ParseBool(strings.TrimSpace(raw))
		if err == nil {
			return natMode
		}
		if m.natModeWarned.CompareAndSwap(false, true) {
			m.log.Warn().Str("nat-mode", raw).Msg("Invalid value for nat-mode, falling back to false")
		}
	}
	return false
}

// clientEndpoint returns the IPv4 address and UDP port to embed in client HPAI fields
// (SEARCH_REQUEST, CONNECT_REQUEST, CONNECTIONSTATE_REQUEST, DISCONNECT_REQUEST).
// In NAT mode (KNX Standard 3/8/2 §5.2.3) this is 0.0.0.0:0; otherwise it is the
// UDP transport's local IPv4 address and port.
func (m *Connection) clientEndpoint() (driverModel.IPAddress, uint16, error) {
	if m.getNatMode() {
		return driverModel.NewIPAddress([]byte{0, 0, 0, 0}), 0, nil
	}
	localAddress, err := m.getLocalAddress()
	if err != nil {
		return nil, 0, errors.Wrap(err, "error getting local address")
	}
	if localAddress == nil {
		return nil, 0, errors.New("error getting local address: local address is nil")
	}
	ipv4 := localAddress.IP.To4()
	if ipv4 == nil {
		return nil, 0, errors.Errorf("error getting local address: %v is not an IPv4 address", localAddress.IP)
	}
	if localAddress.Port < 0 || localAddress.Port > math.MaxUint16 {
		return nil, 0, errors.Errorf("error getting local address: port %d out of range", localAddress.Port)
	}
	return driverModel.NewIPAddress(slices.Clone(ipv4)), uint16(localAddress.Port), nil
}

func (m *Connection) addSubscriber(subscriber *Subscriber) {
	m.subscribersMutex.Lock()
	defer m.subscribersMutex.Unlock()
	if slices.Contains(m.subscribers, subscriber) {
		m.log.Debug().Interface("subscriber", subscriber).Msg("Subscriber already added")
		return
	}
	m.subscribers = append(m.subscribers, subscriber)
}

func (m *Connection) removeSubscriber(subscriber *Subscriber) {
	m.subscribersMutex.Lock()
	defer m.subscribersMutex.Unlock()
	m.subscribers = slices.DeleteFunc(m.subscribers, func(other *Subscriber) bool {
		return other == subscriber
	})
}

// getSubscribers returns a snapshot of the currently registered subscribers so the
// callers can iterate them without holding the lock while calling into them.
func (m *Connection) getSubscribers() []*Subscriber {
	m.subscribersMutex.RLock()
	defer m.subscribersMutex.RUnlock()
	return slices.Clone(m.subscribers)
}

// knxAddressEqual compares two individual knx addresses by value. The generated model
// types are interfaces backed by pointers, so "==" would compare identities instead.
func knxAddressEqual(a, b driverModel.KnxAddress) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.GetMainGroup() == b.GetMainGroup() &&
		a.GetMiddleGroup() == b.GetMiddleGroup() &&
		a.GetSubGroup() == b.GetSubGroup()
}

// knxAddressKey turns an individual knx address into a value which identifies it, for use as a
// map key: the generated model types are pointers, so two instances of one address would be two
// different keys.
func knxAddressKey(address driverModel.KnxAddress) uint16 {
	return uint16(address.GetMainGroup()&0x0F)<<12 | uint16(address.GetMiddleGroup()&0x0F)<<8 | uint16(address.GetSubGroup())
}

// getDeviceConnection returns the fully initialized transport layer connection to the device at
// the given address. While a DeviceConnect is still initializing that device, it reports false so
// concurrent callers wait on single-flight DeviceConnect instead of seeing zero descriptor/maxApdu.
func (m *Connection) getDeviceConnection(address driverModel.KnxAddress) (*KnxDeviceConnection, bool) {
	m.Lock()
	defer m.Unlock()
	key := knxAddressKey(address)
	if m.deviceConnecting[key] != nil {
		return nil, false
	}
	connection, ok := m.DeviceConnections[key]
	return connection, ok
}

// getReadyDeviceConnection returns the transport layer connection to address only when it is
// neither mid-connect nor mid-disconnect, so callers fall through to DeviceConnect to wait for
// an in-flight T_Disconnect to complete instead of reusing a closing connection.
func (m *Connection) getReadyDeviceConnection(address driverModel.KnxAddress) (*KnxDeviceConnection, bool) {
	m.Lock()
	defer m.Unlock()
	key := knxAddressKey(address)
	if m.deviceConnecting[key] != nil || m.deviceDisconnecting[key] != nil {
		return nil, false
	}
	connection, ok := m.DeviceConnections[key]
	return connection, ok
}

// addDeviceConnection registers the transport layer connection to a device.
func (m *Connection) addDeviceConnection(connection *KnxDeviceConnection) {
	m.Lock()
	defer m.Unlock()
	m.DeviceConnections[knxAddressKey(connection.address)] = connection
}

// removeDeviceConnection forgets the transport layer connection to the device at the given address.
func (m *Connection) removeDeviceConnection(address driverModel.KnxAddress) {
	m.Lock()
	defer m.Unlock()
	key := knxAddressKey(address)
	delete(m.DeviceConnections, key)
	if m.deviceLeases[key] > 0 {
		// Any connection re-established while a browser lease is active belongs to the browser.
		m.deviceOwnedByBrowser[key] = true
	}
}

// removeOwnDeviceConnection forgets the given connection to the device at the given address, a nil
// connection standing for one that was never registered. It reports false, and leaves it alone,
// if another connection to that device is registered.
func (m *Connection) removeOwnDeviceConnection(address driverModel.KnxAddress, connection *KnxDeviceConnection) bool {
	m.Lock()
	defer m.Unlock()
	key := knxAddressKey(address)
	registered, ok := m.DeviceConnections[key]
	if ok && registered != connection {
		return false
	}
	delete(m.DeviceConnections, key)
	if m.deviceLeases[key] > 0 {
		m.deviceOwnedByBrowser[key] = true
	}
	return true
}

// acquireDeviceLease records an active browser user of the device at address. Nested or concurrent
// browse queries share one transport layer connection; only the last holder to release disconnects
// it, and only if the browser (rather than a prior caller) opened that connection. If a previous
// release is currently disconnecting that device, acquireDeviceLease waits for it to finish first.
func (m *Connection) acquireDeviceLease(ctx context.Context, address driverModel.KnxAddress) error {
	key := knxAddressKey(address)
	for {
		m.Lock()
		if ch := m.deviceDisconnecting[key]; ch != nil {
			m.Unlock()
			select {
			case <-ch:
				continue
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if m.deviceLeases == nil {
			m.deviceLeases = map[uint16]int{}
			m.deviceOwnedByBrowser = map[uint16]bool{}
		}
		if m.deviceLeases[key] == 0 {
			_, alreadyConnected := m.DeviceConnections[key]
			_, alreadyConnecting := m.deviceConnecting[key]
			m.deviceOwnedByBrowser[key] = !alreadyConnected && !alreadyConnecting
		}
		m.deviceLeases[key]++
		m.Unlock()
		return nil
	}
}

// releaseDeviceLease drops one browser lease for address and reports whether the caller was the
// last browser holder of a browser-opened connection and should now send T_Disconnect. When it
// returns true, the caller must invoke the returned finish function after DeviceDisconnect returns
// so any concurrent acquireDeviceLease waiting for that disconnect can proceed.
func (m *Connection) releaseDeviceLease(address driverModel.KnxAddress) (bool, func()) {
	m.Lock()
	defer m.Unlock()
	key := knxAddressKey(address)
	if m.deviceLeases[key] > 1 {
		m.deviceLeases[key]--
		return false, nil
	}
	delete(m.deviceLeases, key)
	owned := m.deviceOwnedByBrowser[key]
	delete(m.deviceOwnedByBrowser, key)
	if !owned {
		return false, nil
	}
	if _, connected := m.DeviceConnections[key]; !connected {
		return false, nil
	}
	if m.deviceDisconnecting == nil {
		m.deviceDisconnecting = map[uint16]chan struct{}{}
	}
	done := make(chan struct{})
	m.deviceDisconnecting[key] = done
	return true, func() {
		m.Lock()
		if m.deviceDisconnecting[key] == done {
			delete(m.deviceDisconnecting, key)
		}
		m.Unlock()
		close(done)
	}
}

// deviceConnectionAddresses returns the addresses of all devices with a transport layer connection.
func (m *Connection) deviceConnectionAddresses() []driverModel.KnxAddress {
	m.Lock()
	defer m.Unlock()
	addresses := make([]driverModel.KnxAddress, 0, len(m.DeviceConnections))
	for _, connection := range m.DeviceConnections {
		addresses = append(addresses, connection.address)
	}
	return addresses
}

func (m *Connection) sliceEqual(a, b []byte) bool {
	if len(a) != len(b) {
		return false
	}
	for i, v := range a {
		if v != b[i] {
			return false
		}
	}
	return true
}

func (m *Connection) getLocalAddress() (*net.UDPAddr, error) {
	transportInstanceExposer, ok := m.messageCodec.(spi.TransportInstanceExposer)
	if !ok {
		return nil, errors.New("used transport, is not a TransportInstanceExposer")
	}

	// Prepare a SearchReq
	udpTransportInstance, ok := transportInstanceExposer.GetTransportInstance().(*udp.TransportInstance)
	if !ok {
		return nil, errors.New("used transport, is not a UdpTransportInstance")
	}

	return udpTransportInstance.LocalAddress, nil
}

func (m *Connection) getNewSequenceCounter() uint8 {
	sequenceCounter := atomic.AddInt32(&m.SequenceCounter, 1)
	if sequenceCounter >= math.MaxUint8 {
		atomic.StoreInt32(&m.SequenceCounter, -1)
		sequenceCounter = -1
	}
	return uint8(sequenceCounter)
}

func (m *Connection) getNextCounter(targetAddress driverModel.KnxAddress) uint8 {
	m.Lock()
	defer m.Unlock()

	connection, ok := m.DeviceConnections[knxAddressKey(targetAddress)]
	if !ok {
		return 0
	}
	counter := connection.counter
	connection.counter++
	if connection.counter >= 16 {
		connection.counter = 0
	}
	return counter
}

func KnxAddressToString(knxAddress driverModel.KnxAddress) string {
	return fmt.Sprintf("%d.%d.%d", knxAddress.GetMainGroup(), knxAddress.GetMiddleGroup(), knxAddress.GetSubGroup())
}

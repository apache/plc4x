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
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	"github.com/apache/plc4x/plc4go/pkg/api/values"
	driverModel "github.com/apache/plc4x/plc4go/protocols/knxnetip/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/interceptors"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/tracer"
	"github.com/apache/plc4x/plc4go/spi/transports"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

//go:generate go tool plc4xGenerator -type=ConnectionMetadata
type ConnectionMetadata struct {
	KnxMedium         driverModel.KnxMedium `stringer:"true"`
	GatewayName       string
	GatewayKnxAddress string
	ClientKnxAddress  string

	ProjectNumber          uint8
	InstallationNumber     uint8
	DeviceSerialNumber     []byte
	DeviceMulticastAddress []byte
	DeviceMacAddress       []byte
	SupportedServices      []string
}

func (m *ConnectionMetadata) GetConnectionAttributes() map[string]string {
	return map[string]string{
		"KnxMedium":         m.KnxMedium.String(),
		"GatewayName":       m.GatewayName,
		"GatewayKnxAddress": m.GatewayKnxAddress,
		"ClientKnxAddress":  m.ClientKnxAddress,

		"ProjectNumber":          strconv.Itoa(int(m.ProjectNumber)),
		"InstallationNumber":     strconv.Itoa(int(m.InstallationNumber)),
		"DeviceSerialNumber":     ByteArrayToString(m.DeviceSerialNumber, " "),
		"DeviceMulticastAddress": ByteArrayToString(m.DeviceMulticastAddress, "."),
		"DeviceMacAddress":       ByteArrayToString(m.DeviceMacAddress, ":"),
		"SupportedServices":      strings.Join(m.SupportedServices, ", "),
	}
}

func (m *ConnectionMetadata) CanRead() bool {
	return true
}

func (m *ConnectionMetadata) CanWrite() bool {
	return true
}

func (m *ConnectionMetadata) CanSubscribe() bool {
	return true
}

func (m *ConnectionMetadata) CanBrowse() bool {
	return true
}

type KnxDeviceConnection struct {
	address          driverModel.KnxAddress
	counter          uint8
	deviceDescriptor uint16
	maxApdu          atomic.Uint32
}

func (c *KnxDeviceConnection) getMaxApdu() uint16 {
	return uint16(c.maxApdu.Load())
}

func (c *KnxDeviceConnection) setMaxApdu(v uint16) {
	c.maxApdu.Store(uint32(v))
}

type KnxMemoryReadFragment struct {
	numElements     uint8
	startingAddress uint16
}

// connectionStateInterval is how often a ConnectionStateRequest is sent to the
// gateway in order to keep the tunneling connection alive. Gateways typically
// drop a tunnel after 120s of silence, the KNX spec recommends 60s.
// (Java: KnxNetIpConnection#HEARTBEAT_INTERVAL_MS)
const connectionStateInterval = 60 * time.Second

// maxConsecutiveKeepaliveFailures is the number of consecutive unanswered or failed
// ConnectionStateRequests after which the tunneling connection is considered dead
// and closed (KNXnet/IP Core §5.4).
const maxConsecutiveKeepaliveFailures = 3

// defaultRequestTimeout mirrors the "request-timeout-ms" default of the java driver
// (KnxNetIpConfiguration#requestTimeout = 10_000ms).
const defaultRequestTimeout = 10 * time.Second

// lateConnectResponseGrace is how long a connection request waits on for a CONNECT_RESPONSE
// after it timed out (or Connect was cancelled), so a tunnel the gateway assigns late can be
// disconnected instead of staying taken for the gateway's connection alive time (two minutes).
// It only delays a Connect that fails anyway, on a gateway that answered the search request.
const lateConnectResponseGrace = 2 * time.Second

type closeState struct {
	done chan struct{}
	wg   sync.WaitGroup
	err  error
}

type connectState struct {
	done      chan struct{}
	cancel    context.CancelFunc
	connected bool
}

type subscriberDelivery struct {
	ctx                context.Context
	subscribers        []*Subscriber
	destinationAddress []byte
	payload            []byte
	changed            bool
}

type consumerSession struct {
	queue chan subscriberDelivery
	stop  chan struct{}
}

type Connection struct {
	messageCodec spi.MessageCodec
	options      map[string][]string
	tagHandler   spi.PlcTagHandler
	valueHandler spi.PlcValueHandler
	// connectionStateLock guards connectionStateTimer, quitConnectionStateTimer,
	// cancelKeepalive and keepaliveDone, which are touched both by the codec worker (on
	// every incoming message) and by the connect/close paths.
	connectionStateLock      sync.Mutex
	connectionStateTimer     *time.Ticker
	quitConnectionStateTimer chan struct{}
	// cancelKeepalive cancels the ConnectionStateRequest the keepalive sender is waiting for.
	cancelKeepalive context.CancelFunc
	// keepaliveDone is closed once the keepalive sender ended.
	keepaliveDone chan struct{}
	// keepaliveInterval is the interval of the keepalive-ticker. A zero value means
	// connectionStateInterval; it is only ever set to something else by the tests, which
	// can't wait a minute for a heartbeat.
	keepaliveInterval time.Duration
	// lateConnectResponseGrace overrides the package constant of the same name when set; only
	// the tests do.
	lateConnectResponseGrace time.Duration
	// subscribersMutex guards subscribers, which is appended to / removed from by the
	// (un)subscription paths while the codec worker iterates it on every incoming
	// group-value write.
	subscribersMutex sync.RWMutex
	subscribers      []*Subscriber

	valueCache      map[uint16][]byte
	valueCacheMutex sync.RWMutex
	metadata        *ConnectionMetadata
	buildingKey     []byte

	// Used for detecting connection problems
	connectionTimeoutTimer *time.Timer

	GatewayKnxAddress             driverModel.KnxAddress
	ClientKnxAddress              driverModel.KnxAddress
	CommunicationChannelId        uint8
	SequenceCounter               int32
	TunnelingRequestExpectationId int32
	// DeviceConnections holds the transport layer connections to the devices on the bus, keyed by
	// knxAddressKey. It is guarded by the connection's mutex: use the deviceConnection accessors.
	DeviceConnections    map[uint16]*KnxDeviceConnection
	deviceConnecting     map[uint16]chan struct{}
	deviceLeases         map[uint16]int
	deviceOwnedByBrowser map[uint16]bool
	deviceDisconnecting  map[uint16]chan struct{}

	requestInterceptor interceptors.RequestInterceptor
	sync.Mutex

	// connectionCtx lives from Connect to Close for the connection's own background workers
	// (such as the tunneling handler). opsCtx is cancelled as soon as Close starts, so in-flight
	// caller operations unwind and drain before Close disconnects devices and the gateway.
	// Guarded by wgMu together with closing, closeState, connectState and WaitGroup additions.
	connectionCtx       context.Context
	cancelConnectionCtx context.CancelFunc
	opsCtx              context.Context
	cancelOpsCtx        context.CancelFunc
	// opCancels holds the cancel function of every running caller operation (startOperation,
	// enterOperation), so closing cancels them synchronously; nextOpId keys it.
	opCancels map[uint64]context.CancelFunc
	nextOpId  uint64

	connectionId string
	tracer       tracer.Tracer

	wgMu         sync.Mutex
	closing      bool
	closeState   *closeState
	connectState *connectState
	opWg         sync.WaitGroup // caller-initiated operations, drained before gateway disconnect
	wg           sync.WaitGroup // internal connection workers (tunneling handler, keepalive, T_ACK)

	// Serial subscription event delivery queue/worker, decoupled from Close to prevent a
	// re-entrant deadlock when a subscription consumer calls Connection.Close().
	consumerMu      sync.Mutex
	consumerSession *consumerSession
	consumerClosed  bool
	consumerWg      sync.WaitGroup

	passLogToModel bool
	log            zerolog.Logger
	_options       []options.WithOption // Used to pass them downstream

	invalidated       atomic.Bool
	channelInvalid    atomic.Bool
	keepaliveFailures atomic.Int32
	sessionGen        atomic.Uint64
	natModeWarned     atomic.Bool
}

var (
	_ spi.TransportInstanceExposer = (*Connection)(nil)
)

func (m *Connection) String() string {
	return fmt.Sprintf("knx.Connection{}")
}

type KnxReadResult struct {
	value    values.PlcValue
	numItems uint8
	err      error
}

// KnxWriteResult is the outcome of a single group-address write. A nil err means the
// gateway acknowledged and confirmed the frame.
type KnxWriteResult struct {
	err error
}

type KnxDeviceConnectResult struct {
	connection *KnxDeviceConnection
	err        error
}

type KnxDeviceDisconnectResult struct {
	connection *KnxDeviceConnection
	err        error
}

type KnxDeviceAuthenticateResult struct {
	err error
}

type InternalResult struct {
	responseMessage spi.Message
	err             error
}

func NewConnection(transportInstance transports.TransportInstance, connectionOptions map[string][]string, tagHandler spi.PlcTagHandler, _options ...options.WithOption) *Connection {
	passLoggerToModel, _ := options.ExtractPassLoggerToModel(_options...)
	customLogger := options.ExtractCustomLoggerOrDefaultToGlobal(_options...)
	connection := &Connection{
		options:      connectionOptions,
		tagHandler:   tagHandler,
		valueHandler: NewValueHandler(),
		requestInterceptor: interceptors.NewSingleItemRequestInterceptor(
			spiModel.NewDefaultPlcReadRequest,
			spiModel.NewDefaultPlcWriteRequest,
			spiModel.NewDefaultPlcReadResponse,
			spiModel.NewDefaultPlcWriteResponse,
			_options...,
		),
		subscribers:       []*Subscriber{},
		valueCache:        map[uint16][]byte{},
		valueCacheMutex:   sync.RWMutex{},
		metadata:          &ConnectionMetadata{},
		DeviceConnections: map[uint16]*KnxDeviceConnection{},
		passLogToModel:    passLoggerToModel,
		log:               customLogger,
		_options:          _options,
	}

	if traceEnabledOption, ok := connectionOptions["traceEnabled"]; ok {
		if len(traceEnabledOption) == 1 {
			connection.tracer = tracer.NewTracer(connection.connectionId, _options...)
		}
	}
	// If a building key was provided, save that in a dedicated variable
	if buildingKey, ok := connectionOptions["buildingKey"]; ok {
		bc, err := hex.DecodeString(buildingKey[0])
		if err == nil {
			connection.buildingKey = bc
		}
	}
	connection.messageCodec = NewMessageCodec(transportInstance, connection.interceptIncomingMessage, _options...)
	return connection
}

func (m *Connection) GetConnectionId() string {
	return m.connectionId
}

func (m *Connection) IsTraceEnabled() bool {
	return m.tracer != nil
}

func (m *Connection) GetTracer() tracer.Tracer {
	return m.tracer
}

func (m *Connection) Connect(ctx context.Context) error {
	// If a previous Close() or Connect() is still in flight, wait for it to finish before
	// resetting lifecycle state or starting new workers (so wg.Go never races an active wg.Wait).
	m.wgMu.Lock()
	for m.closeState != nil || m.connectState != nil {
		if prevClose := m.closeState; prevClose != nil {
			m.wgMu.Unlock()
			select {
			case <-prevClose.done:
				prevClose.wg.Wait()
			case <-ctx.Done():
				return errors.Wrap(ctx.Err(), "cancelled while waiting for previous close to finish")
			}
			m.wgMu.Lock()
			if m.closeState == prevClose {
				m.closeState = nil
			}
			continue
		}
		prevConnect := m.connectState
		m.wgMu.Unlock()
		select {
		case <-prevConnect.done:
		case <-ctx.Done():
			return errors.Wrap(ctx.Err(), "cancelled while waiting for previous connect to finish")
		}
		m.wgMu.Lock()
	}
	connectCtx, connectCancel := context.WithCancel(ctx)
	cs := &connectState{
		done:   make(chan struct{}),
		cancel: connectCancel,
	}
	// Claim connectState while keeping closing/consumerClosed as-is so no second Connect or
	// consumer delivery can start while we wait for any previous session's consumer loop to exit.
	m.connectState = cs
	m.wgMu.Unlock()

	defer func() {
		connectCancel()
		m.wgMu.Lock()
		if m.connectState == cs {
			m.connectState = nil
		}
		m.wgMu.Unlock()
		close(cs.done)
	}()

	// Wait for any exiting consumer loop from a previous Close() before re-enabling deliveries.
	m.consumerWg.Wait()

	// Lock order is strictly consumerMu -> wgMu.
	m.consumerMu.Lock()
	m.wgMu.Lock()
	if m.closeState != nil {
		m.wgMu.Unlock()
		m.consumerMu.Unlock()
		return errors.New("connection closed during connect")
	}
	// Reset invalidation and heartbeat state before we start a new connection attempt.
	m.sessionGen.Add(1)
	m.invalidated.Store(false)
	m.channelInvalid.Store(false)
	m.keepaliveFailures.Store(0)
	connectionCtx, cancelConnectionCtx := context.WithCancel(context.WithoutCancel(ctx))
	opsCtx, cancelOpsCtx := context.WithCancel(context.WithoutCancel(ctx))
	m.cancelOperationsLocked()
	if m.cancelConnectionCtx != nil {
		m.cancelConnectionCtx()
	}
	m.closing = false
	m.consumerClosed = false
	m.connectionCtx, m.cancelConnectionCtx = connectionCtx, cancelConnectionCtx
	m.opsCtx, m.cancelOpsCtx = opsCtx, cancelOpsCtx
	m.wgMu.Unlock()
	m.consumerMu.Unlock()

	// Open the UDP Connection
	err := m.messageCodec.Connect(connectCtx)
	if err != nil {
		return m.doSomethingAndClose(func() error { return errors.Wrap(err, "error opening connection") })
	}

	// Send a search request before connecting to the device.
	searchResponse, err := m.sendGatewaySearchRequest(connectCtx)
	if err != nil {
		return m.doSomethingAndClose(func() error { return errors.Wrap(err, "error discovering device capabilities") })
	}

	// Save some important information
	dibDeviceInfo := searchResponse.GetDibDeviceInfo()
	m.metadata.KnxMedium = dibDeviceInfo.GetKnxMedium()
	m.metadata.GatewayName = string(bytes.Trim(dibDeviceInfo.GetDeviceFriendlyName(), "\x00"))
	m.GatewayKnxAddress = dibDeviceInfo.GetKnxAddress()
	m.metadata.GatewayKnxAddress = KnxAddressToString(m.GatewayKnxAddress)
	m.metadata.ProjectNumber = dibDeviceInfo.GetProjectInstallationIdentifier().GetProjectNumber()
	m.metadata.InstallationNumber = dibDeviceInfo.GetProjectInstallationIdentifier().GetInstallationNumber()
	m.metadata.DeviceSerialNumber = dibDeviceInfo.GetKnxNetIpDeviceSerialNumber()
	m.metadata.DeviceMulticastAddress = dibDeviceInfo.GetKnxNetIpDeviceMulticastAddress().GetAddr()
	m.metadata.DeviceMacAddress = dibDeviceInfo.GetKnxNetIpDeviceMacAddress().GetAddr()
	m.metadata.SupportedServices = []string{}
	supportsTunneling := false
	for _, serviceId := range searchResponse.GetDibSuppSvcFamilies().GetServiceIds() {
		m.metadata.SupportedServices = append(m.metadata.SupportedServices, serviceFamilyName(serviceId))
		// If this is an instance of the "tunneling", service, this connection supports tunneling
		if _, ok := serviceId.(driverModel.KnxNetIpTunneling); ok {
			supportsTunneling = true
		}
	}

	// If the current device supports tunneling, create a tunneling connection.
	// Via this connection we then get access to the entire KNX network this Gateway is connected to.
	if supportsTunneling {
		// Discard any stale frames left buffered from a previous session before opening a new
		// tunnel so a leftover DisconnectRequest cannot tear down the new connection if the
		// gateway reuses the same communication channel ID.
		m.drainDefaultIncomingMessageChannel()

		// As soon as we got a successful search-response back, send a connection request.
		connectionResponse, err := m.sendGatewayConnectionRequest(connectCtx)
		if err != nil {
			return m.doSomethingAndClose(func() error { return errors.Wrap(err, "error connecting to device") })
		}

		// Save the communication channel id
		m.CommunicationChannelId = connectionResponse.GetCommunicationChannelId()

		// Reset the sequence counter
		m.SequenceCounter = -1

		// If the connection was successful, the gateway will now forward any packets
		// on the KNX bus that are broadcast packets to us, so we have to setup things
		// to handle these incoming messages.
		switch connectionResponse.GetStatus() {
		case driverModel.Status_NO_ERROR:
			// Save the KNX Address the Gateway assigned to us for this connection.
			// We asked for a tunnel connection: without its data block there is no address to
			// send from. The gateway assigned the channel all the same, so give it back.
			tunnelConnectionDataBlock, ok := connectionResponse.GetConnectionResponseDataBlock().(driverModel.ConnectionResponseDataBlockTunnelConnection)
			if !ok {
				m.releaseTunnel(connectionResponse)
				return m.doSomethingAndClose(func() error {
					return errors.Errorf("expected a tunnel connection data block in the connection response, got %T", connectionResponse.GetConnectionResponseDataBlock())
				})
			}
			m.ClientKnxAddress = tunnelConnectionDataBlock.GetKnxAddress()

			// Create a go routine to handle incoming tunneling-requests which haven't been
			// handled by any other handler. This is where usually the GroupValueWrite messages
			// are being handled.
			m.log.Debug().Msg("Starting tunneling handler")
			if !m.startWorker(func() {
				defer func() {
					if err := recover(); err != nil {
						m.log.Error().
							Str("stack", string(debug.Stack())).
							Interface("err", err).
							Msg("panic-ed")
					}
				}()
				defaultIncomingMessageChannel := m.messageCodec.GetDefaultIncomingMessageChannel()
				for {
					var incomingMessage spi.Message
					select {
					case <-connectionCtx.Done():
						m.log.Debug().Msg("Tunneling handler stopped")
						return
					case incomingMessage = <-defaultIncomingMessageChannel:
					}
					if connectionCtx.Err() != nil {
						m.log.Debug().Msg("Tunneling handler stopped")
						return
					}
					if disconnectRequest, ok := incomingMessage.(driverModel.DisconnectRequest); ok {
						if m.handleIncomingDisconnectRequest(connectionCtx, disconnectRequest) {
							return
						}
						continue
					}
					tunnelingRequest, ok := incomingMessage.(driverModel.TunnelingRequest)
					if !ok {
						tunnelingResponse, ok := incomingMessage.(driverModel.TunnelingResponse)
						if ok {
							// The gateway's ACK of a tunnelling request nobody waits for: only
							// group value writes wait for theirs.
							m.log.Trace().Interface("tunnelingResponse", tunnelingResponse).Msg("Got an unhandled TunnelingResponse message")
						} else {
							m.log.Warn().Interface("incomingMessage", incomingMessage).Msg("Not a TunnelingRequest or TunnelingResponse message")
						}
						continue
					}

					if tunnelingRequest.GetTunnelingRequestDataBlock().GetCommunicationChannelId() != m.CommunicationChannelId {
						m.log.Warn().Interface("tunnelingRequest", tunnelingRequest).Msg("Not for this connection")
						continue
					}

					lDataInd, ok := tunnelingRequest.GetCemi().(driverModel.LDataInd)
					if !ok {
						continue
					}
					// Get APDU, source and target address
					lDataFrameData, ok := lDataInd.GetDataFrame().(driverModel.LDataExtended)
					if !ok {
						m.log.Debug().Type("dataFrame", lDataInd.GetDataFrame()).Msg("Skipping an L_Data.ind without an extended data frame")
						continue
					}
					sourceAddress := lDataFrameData.GetSourceAddress()

					// If this is not an APDU, there is no need to further handle it.
					if lDataFrameData.GetApdu() == nil {
						continue
					}

					// If this is an incoming disconnect request, remove the device
					// from the device connections, otherwise handle it as normal
					// incoming message.
					apduControlContainer, ok := lDataFrameData.GetApdu().(driverModel.ApduControlContainer)
					if ok {
						_, ok := apduControlContainer.GetControlApdu().(driverModel.ApduControlDisconnect)
						if ok {
							m.removeDeviceConnection(sourceAddress)
						}
					} else {
						m.handleIncomingTunnelingRequest(connectionCtx, tunnelingRequest)
					}
				}
			}) {
				// Close() started concurrently before the tunneling handler could start:
				// release the freshly assigned tunnel and tear down the codec.
				m.releaseTunnel(connectionResponse)
				return m.doSomethingAndClose(func() error { return errors.New("connection closed during connect") })
			}

			// Start sending periodic ConnectionStateRequests, otherwise the
			// gateway will drop the tunneling connection after a while.
			m.startConnectionStateTimer()

			// Fire the "connected" event
		case driverModel.Status_NO_MORE_CONNECTIONS:
			return m.doSomethingAndClose(func() error { return errors.New("no more connections") })
		default:
			return m.doSomethingAndClose(func() error {
				return errors.Errorf("got a return status of: %s", connectionResponse.GetStatus())
			})
		}
	} else {
		return m.doSomethingAndClose(func() error { return errors.New("this device doesn't support tunneling") })
	}

	if m.isClosing() {
		// Close() started after the tunneling handler started and is waiting on cs.done
		// to tear down the live tunnel, timer, and codec.
		cs.connected = true
		return errors.New("connection closed during connect")
	}
	cs.connected = true
	return nil
}

// serviceFamilyName names a service family of a SEARCH_RESPONSE for the connection metadata,
// e.g. "KnxNetIpTunneling v1".
func serviceFamilyName(serviceId driverModel.ServiceId) string {
	var name string
	switch serviceId.(type) {
	case driverModel.KnxNetIpCore:
		name = "KnxNetIpCore"
	case driverModel.KnxNetIpDeviceManagement:
		name = "KnxNetIpDeviceManagement"
	case driverModel.KnxNetIpTunneling:
		name = "KnxNetIpTunneling"
	case driverModel.KnxNetIpRouting:
		name = "KnxNetIpRouting"
	case driverModel.KnxNetRemoteLogging:
		name = "KnxNetRemoteLogging"
	case driverModel.KnxNetRemoteConfigurationAndDiagnosis:
		name = "KnxNetRemoteConfigurationAndDiagnosis"
	case driverModel.KnxNetObjectServer:
		name = "KnxNetObjectServer"
	default:
		return fmt.Sprintf("ServiceFamily(0x%02X)", serviceId.GetServiceType())
	}
	if versioned, ok := serviceId.(interface{ GetVersion() uint8 }); ok {
		return fmt.Sprintf("%s v%d", name, versioned.GetVersion())
	}
	return name
}

func (m *Connection) doSomethingAndClose(something func() error) error {
	err := something()
	m.stopOperationsContext()
	m.stopConnectionContext()
	return errors.Join(err, m.messageCodec.Disconnect())
}

type keepaliveOutcome uint8

const (
	keepaliveOK keepaliveOutcome = iota
	keepaliveRetry
	keepaliveStop
)

// startConnectionStateTimer starts the keepalive-ticker which periodically sends
// a ConnectionStateRequest to the gateway. Calling it more than once is a no-op.
func (m *Connection) startConnectionStateTimer() {
	m.connectionStateLock.Lock()
	defer m.connectionStateLock.Unlock()
	if m.connectionStateTimer != nil {
		return
	}
	m.keepaliveFailures.Store(0)
	ticker := time.NewTicker(m.getKeepaliveInterval())
	quit := make(chan struct{})
	keepaliveCtx, cancelKeepalive := context.WithCancel(context.Background())
	done := make(chan struct{})
	if !m.startWorker(func() {
		defer close(done)
		defer func() {
			if err := recover(); err != nil {
				m.log.Error().
					Str("stack", string(debug.Stack())).
					Interface("err", err).
					Msg("panic-ed")
			}
		}()
		for {
			select {
			case <-quit:
				m.log.Debug().Msg("Stopping connection-state timer")
				return
			case <-ticker.C:
				for range maxConsecutiveKeepaliveFailures {
					switch m.sendKeepalive(keepaliveCtx) {
					case keepaliveStop:
						return
					case keepaliveOK:
						goto nextTick
					case keepaliveRetry:
						// KNXnet/IP Core §5.4: repeat an unanswered ConnectionStateRequest
						// up to maxConsecutiveKeepaliveFailures before closing.
						select {
						case <-quit:
							m.log.Debug().Msg("Stopping connection-state timer")
							return
						default:
						}
					}
				}
			nextTick:
			}
		}
	}) {
		ticker.Stop()
		cancelKeepalive()
		return
	}
	m.connectionStateTimer = ticker
	m.quitConnectionStateTimer = quit
	m.cancelKeepalive = cancelKeepalive
	m.keepaliveDone = done
}

// getKeepaliveInterval returns the interval the keepalive-ticker runs at.
func (m *Connection) getKeepaliveInterval() time.Duration {
	if m.keepaliveInterval > 0 {
		return m.keepaliveInterval
	}
	return connectionStateInterval
}

// sendKeepalive sends a single ConnectionStateRequest and evaluates the response per
// KNXnet/IP Core §5.4 (Heartbeat / Connectionstate). It returns keepaliveOK on Status_NO_ERROR,
// keepaliveRetry on a retryable timeout/error below the threshold, and keepaliveStop when the
// keepalive loop must exit because the timer was cancelled or the tunneling connection died.
func (m *Connection) sendKeepalive(ctx context.Context) keepaliveOutcome {
	if ctx.Err() != nil {
		return keepaliveStop
	}
	reqCtx, cancelFunc := utils.WithNamedTimeout(ctx, "connection state request timeout", m.getRequestTimeout())
	defer cancelFunc()
	connectionStateResponse, err := m.sendConnectionStateRequest(reqCtx)
	if err != nil {
		if ctx.Err() != nil {
			// Keepalive was cancelled during shutdown; do not count as a gateway failure.
			return keepaliveStop
		}
		failures := m.keepaliveFailures.Add(1)
		m.log.Warn().Err(err).Int32("consecutiveFailures", failures).Msg("Error sending connection state request")
		if failures >= maxConsecutiveKeepaliveFailures {
			m.log.Warn().Int32("consecutiveFailures", failures).Msg("Closing connection after consecutive connection state failures")
			m.closeFromWorker(false)
			return keepaliveStop
		}
		return keepaliveRetry
	}
	if connectionStateResponse == nil {
		failures := m.keepaliveFailures.Add(1)
		m.log.Warn().Int32("consecutiveFailures", failures).Msg("Got an empty connection state response")
		if failures >= maxConsecutiveKeepaliveFailures {
			m.log.Warn().Int32("consecutiveFailures", failures).Msg("Closing connection after consecutive connection state failures")
			m.closeFromWorker(false)
			return keepaliveStop
		}
		return keepaliveRetry
	}
	if status := connectionStateResponse.GetStatus(); status != driverModel.Status_NO_ERROR {
		m.log.Warn().
			Stringer("status", status).
			Msg("Got a non-OK status for the connection state request; closing connection")
		m.closeFromWorker(status == driverModel.Status_INVALID_CONNECTION_ID)
		return keepaliveStop
	}
	m.keepaliveFailures.Store(0)
	return keepaliveOK
}

// handleIncomingDisconnectRequest replies to a gateway-initiated DISCONNECT_REQUEST per
// KNXnet/IP Core §5.5 / §7.8.3-§7.8.4. When the channel matches this connection's tunnel,
// it responds with Status_NO_ERROR, triggers connection teardown without sending a client
// DISCONNECT_REQUEST, and returns true so the tunneling handler exits immediately.
func (m *Connection) handleIncomingDisconnectRequest(ctx context.Context, disconnectRequest driverModel.DisconnectRequest) bool {
	channelId := disconnectRequest.GetCommunicationChannelId()
	if channelId != m.CommunicationChannelId {
		m.log.Warn().
			Uint8("receivedChannelId", channelId).
			Uint8("expectedChannelId", m.CommunicationChannelId).
			Msg("Received DisconnectRequest for unknown communication channel")
		m.sendDisconnectResponse(ctx, channelId, driverModel.Status_INVALID_CONNECTION_ID)
		return false
	}
	m.log.Info().
		Uint8("channelId", channelId).
		Msg("Received DisconnectRequest from gateway; closing connection")
	m.sendDisconnectResponse(ctx, channelId, driverModel.Status_NO_ERROR)
	m.closeFromWorker(true)
	return true
}

func (m *Connection) drainDefaultIncomingMessageChannel() {
	if m.messageCodec == nil {
		return
	}
	ch := m.messageCodec.GetDefaultIncomingMessageChannel()
	if ch == nil {
		return
	}
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}

// sendDisconnectResponse sends a DISCONNECT_RESPONSE for channelId with status.
func (m *Connection) sendDisconnectResponse(ctx context.Context, channelId uint8, status driverModel.Status) {
	if m.messageCodec == nil {
		return
	}
	sendCtx, cancel := utils.WithNamedTimeout(ctx, "disconnect response timeout", m.getRequestTimeout())
	defer cancel()
	response := driverModel.NewDisconnectResponse(channelId, status)
	if err := m.messageCodec.Send(sendCtx, "disconnect_response", response); err != nil {
		m.log.Debug().Err(err).Uint8("channelId", channelId).Stringer("status", status).Msg("Error sending DisconnectResponse")
	}
}

// ensureOperationsContextLocked returns the context cancelled at the start of Close to drain
// in-flight caller operations, creating it lazily if Connect has not run yet (e.g. in tests).
// Caller must hold m.wgMu.
func (m *Connection) ensureOperationsContextLocked() context.Context {
	if m.opsCtx == nil {
		m.opsCtx, m.cancelOpsCtx = context.WithCancel(context.Background())
		if m.closing {
			m.cancelOpsCtx()
		}
	}
	return m.opsCtx
}

// isClosing reports whether Close has started.
func (m *Connection) isClosing() bool {
	m.wgMu.Lock()
	defer m.wgMu.Unlock()
	return m.closing
}

// startWorker runs fn on m.wg unless the connection is closing or closed. Holding m.wgMu across
// the closing check and wg.Go prevents an Add after Close has entered wg.Wait.
func (m *Connection) startWorker(fn func()) bool {
	m.wgMu.Lock()
	defer m.wgMu.Unlock()
	if m.closing {
		return false
	}
	m.wg.Go(fn)
	return true
}

// enterOperation registers a synchronous caller operation (such as a BrowseQuery) on m.opWg
// and returns a context that ends when either ctx ends or the connection starts closing, together
// with a finish function the caller must defer. Reports false if the connection is closing or closed.
func (m *Connection) enterOperation(ctx context.Context) (context.Context, func(), bool) {
	m.wgMu.Lock()
	defer m.wgMu.Unlock()
	if m.closing {
		return nil, nil, false
	}
	opCtx, finish := m.newOperationContextLocked(ctx)
	m.opWg.Add(1)
	var once sync.Once
	done := func() {
		once.Do(func() {
			finish()
			m.opWg.Done()
		})
	}
	return opCtx, done, true
}

// startOperation runs fn on m.opWg with a context that ends when either ctx ends or the
// connection starts closing. It reports false without starting fn if the connection is closing.
func (m *Connection) startOperation(ctx context.Context, fn func(context.Context)) bool {
	m.wgMu.Lock()
	defer m.wgMu.Unlock()
	if m.closing {
		return false
	}
	opCtx, finish := m.newOperationContextLocked(ctx)
	m.opWg.Go(func() {
		defer finish()
		fn(opCtx)
	})
	return true
}

// newOperationContextLocked returns the context of a caller operation: it ends when ctx ends or
// when cancelOperationsLocked runs, and finish, which the operation calls when it ends. The
// cancellation is synchronous (not a context.AfterFunc on opsCtx): Close cancels the operations
// under wgMu together with setting closing, so an operation that finds the connection closing
// (a nested operation it starts is refused) always finds its own context done as well, and ends
// as cancelled instead of taking the refusal for a failed request and carrying on.
// Caller must hold m.wgMu.
func (m *Connection) newOperationContextLocked(ctx context.Context) (context.Context, func()) {
	opCtx, cancel := context.WithCancel(ctx)
	if m.ensureOperationsContextLocked().Err() != nil {
		cancel()
		return opCtx, cancel
	}
	if m.opCancels == nil {
		m.opCancels = map[uint64]context.CancelFunc{}
	}
	id := m.nextOpId
	m.nextOpId++
	m.opCancels[id] = cancel
	return opCtx, func() {
		m.wgMu.Lock()
		delete(m.opCancels, id)
		m.wgMu.Unlock()
		cancel()
	}
}

// cancelOperationsLocked cancels opsCtx and the context of every running caller operation.
// Caller must hold m.wgMu.
func (m *Connection) cancelOperationsLocked() {
	if m.cancelOpsCtx != nil {
		m.cancelOpsCtx()
	}
	for _, cancel := range m.opCancels {
		cancel()
	}
}

// stopOperationsContext cancels in-flight caller operations.
func (m *Connection) stopOperationsContext() {
	m.wgMu.Lock()
	defer m.wgMu.Unlock()
	m.cancelOperationsLocked()
}

// stopConnectionContext ends the work the connection does on its own.
func (m *Connection) stopConnectionContext() {
	m.wgMu.Lock()
	cancel := m.cancelConnectionCtx
	m.wgMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// waitWorkers waits for both caller operations and internal connection workers to finish.
func (m *Connection) waitWorkers() {
	m.opWg.Wait()
	m.wg.Wait()
}

// stopConnectionStateTimer stops the keepalive-ticker, cancels a ConnectionStateRequest
// under way and returns once the keepalive sender ended. Calling it more than once
// (or without a prior start) is a no-op. Never call it from the keepalive sender.
func (m *Connection) stopConnectionStateTimer() {
	m.connectionStateLock.Lock()
	if m.connectionStateTimer == nil {
		m.connectionStateLock.Unlock()
		return
	}
	m.connectionStateTimer.Stop()
	m.connectionStateTimer = nil
	close(m.quitConnectionStateTimer)
	m.quitConnectionStateTimer = nil
	m.cancelKeepalive()
	m.cancelKeepalive = nil
	done := m.keepaliveDone
	m.keepaliveDone = nil
	m.connectionStateLock.Unlock()
	<-done
}

func (m *Connection) Close() error {
	m.wgMu.Lock()
	if m.closing {
		state := m.closeState
		m.wgMu.Unlock()
		if state != nil {
			<-state.done
			state.wg.Wait()
			return state.err
		}
		return nil
	}
	state := &closeState{done: make(chan struct{})}
	m.closing = true
	m.closeState = state
	m.cancelOperationsLocked()
	inFlightConnect := m.connectState
	m.wgMu.Unlock()

	return m.finishClose(state, inFlightConnect)
}

// closeFromWorker marks the connection invalidated and triggers asynchronous teardown from
// inside an internal m.wg worker (keepalive or tunneling handler) so that stopConnectionStateTimer
// and m.wg.Wait cannot self-deadlock. The caller must exit immediately after calling this.
func (m *Connection) closeFromWorker(channelInvalid bool) {
	if channelInvalid {
		m.channelInvalid.Store(true)
	}
	m.invalidated.Store(true)

	m.wgMu.Lock()
	if m.closing {
		m.wgMu.Unlock()
		return
	}
	state := &closeState{done: make(chan struct{})}
	m.closing = true
	m.closeState = state
	m.cancelOperationsLocked()
	inFlightConnect := m.connectState
	state.wg.Go(func() {
		if err := m.finishClose(state, inFlightConnect); err != nil {
			m.log.Debug().Err(err).Msg("Error closing connection after tunnel failure")
		}
	})
	m.wgMu.Unlock()
}

func (m *Connection) finishClose(state *closeState, inFlightConnect *connectState) error {
	var closeErr error
	defer func() {
		state.err = closeErr
		close(state.done)
	}()

	// Stop accepting and delivering further subscription events immediately (without waiting on
	// consumerWg, because a subscription consumer may itself be the caller of Close()).
	m.stopConsumerLoop()

	// If Connect() is still in flight, cancel it and wait for it to finish before tearing down.
	skipGatewayDisconnect := false
	if inFlightConnect != nil {
		inFlightConnect.cancel()
		<-inFlightConnect.done
		skipGatewayDisconnect = !inFlightConnect.connected
	}

	// Stop the connection-state checker and wait for its sender, so no ConnectionStateRequest
	// is under way while we shut down.
	m.stopConnectionStateTimer()

	// Cancel and drain all in-flight caller operations before snapshotting DeviceConnections and
	// disconnecting from the gateway, so no operation can register a device after the snapshot
	// or send frames after gateway DISCONNECT.
	m.stopOperationsContext()
	m.opWg.Wait()

	// Disconnect from all knx devices we are still connected to, unless the gateway tunnel
	// is already known to be invalid/closed.
	if skipGatewayDisconnect || m.channelInvalid.Load() {
		for _, targetAddress := range m.deviceConnectionAddresses() {
			m.removeDeviceConnection(targetAddress)
		}
	} else {
		deviceDisconnectCtx, cancelDeviceDisconnect := utils.WithNamedTimeout(context.Background(), "device disconnect close timeout", m.getRequestTimeout())
		defer cancelDeviceDisconnect()
		for _, targetAddress := range m.deviceConnectionAddresses() {
			if m.messageCodec == nil || m.channelInvalid.Load() {
				m.removeDeviceConnection(targetAddress)
				continue
			}
			if deviceDisconnectCtx.Err() != nil {
				// If we got a timeout here, well just continue the device will just auto disconnect.
				m.log.Debug().Err(deviceDisconnectCtx.Err()).Str("targetAddress", KnxAddressToString(targetAddress)).Msg("Timeout disconnecting from device")
				m.removeDeviceConnection(targetAddress)
				continue
			}
			if _, err := m.sendDeviceDisconnectionRequest(deviceDisconnectCtx, targetAddress); err != nil {
				m.log.Debug().Err(err).Str("targetAddress", KnxAddressToString(targetAddress)).Msg("Error disconnecting from device")
			}
			m.removeDeviceConnection(targetAddress)
		}
	}

	// Send a disconnect request from the gateway on its own fresh timeout so an unresponsive
	// device T_Disconnect cannot starve the gateway DISCONNECT. Skip when the gateway already
	// invalidated or disconnected this channel.
	var err error
	if m.messageCodec != nil && !skipGatewayDisconnect && !m.channelInvalid.Load() {
		gatewayDisconnectCtx, cancelGatewayDisconnect := utils.WithNamedTimeout(context.Background(), "gateway disconnect timeout", m.getRequestTimeout())
		defer cancelGatewayDisconnect()
		_, err = m.sendGatewayDisconnectionRequest(gatewayDisconnectCtx)
	}
	// Whatever the gateway says, the connection is gone: stop the tunneling handler and
	// close the UDP socket / codec workers, then wait for remaining internal workers.
	m.stopConnectionContext()
	var disconnectErr error
	if m.messageCodec != nil && m.messageCodec.IsRunning() {
		disconnectErr = m.messageCodec.Disconnect()
	}
	m.wg.Wait()
	if err != nil {
		closeErr = errors.Join(errors.Wrap(err, "got an error while disconnecting"), disconnectErr)
	} else {
		closeErr = disconnectErr
	}
	return closeErr
}

func (m *Connection) IsConnected() bool {
	if m.messageCodec == nil {
		return false
	}

	ctx := context.TODO()
	ctx, cancelFunc := utils.WithNamedTimeout(ctx, "connection status check timeout", m.getRequestTimeout())
	defer cancelFunc()

	if err := m.Ping(ctx); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			m.handleTimeout()
		}
		return false
	}
	return true
}

func (m *Connection) Ping(ctx context.Context) error {
	if m.IsInvalidated() {
		return errors.New("connection has been invalidated")
	}
	if m.messageCodec == nil {
		return errors.New("no message codec")
	}
	opCtx, done, ok := m.enterOperation(ctx)
	if !ok {
		return errors.New("connection is closed")
	}
	gen := m.sessionGen.Load()
	// Send the connection state request
	connectionStateResponse, err := m.sendConnectionStateRequest(opCtx)
	done()
	if err != nil {
		return errors.Wrap(err, "got an error")
	}
	if connectionStateResponse == nil {
		return errors.New("got empty connection state response")
	}
	if status := connectionStateResponse.GetStatus(); status != driverModel.Status_NO_ERROR {
		m.invalidateSession(gen, status == driverModel.Status_INVALID_CONNECTION_ID)
		return errors.Errorf("connection state error: %s", status)
	}
	m.wgMu.Lock()
	if m.sessionGen.Load() == gen && !m.closing {
		m.keepaliveFailures.Store(0)
	}
	m.wgMu.Unlock()
	return nil
}

// invalidateSession invalidates and closes the connection only if it is still on session gen,
// preventing a late response from a previous session's Ping from tearing down a reconnected one.
func (m *Connection) invalidateSession(gen uint64, channelInvalid bool) {
	m.wgMu.Lock()
	if m.sessionGen.Load() != gen {
		m.wgMu.Unlock()
		return
	}
	if channelInvalid {
		m.channelInvalid.Store(true)
	}
	first := !m.invalidated.Swap(true)
	if m.closing {
		state := m.closeState
		m.wgMu.Unlock()
		if state != nil {
			<-state.done
			state.wg.Wait()
		}
		return
	}
	state := &closeState{done: make(chan struct{})}
	m.closing = true
	m.closeState = state
	m.cancelOperationsLocked()
	inFlightConnect := m.connectState
	m.wgMu.Unlock()

	if first {
		m.log.Debug().Msg("invalidating connection")
	}
	if err := m.finishClose(state, inFlightConnect); err != nil && first {
		m.log.Warn().Err(err).Msg("error closing invalidated connection")
	}
}

func (m *Connection) Invalidate() {
	first := !m.invalidated.Swap(true)
	if first {
		m.log.Debug().Msg("invalidating connection")
	}
	if err := m.Close(); err != nil && first {
		m.log.Warn().Err(err).Msg("error closing invalidated connection")
	}
}

func (m *Connection) IsInvalidated() bool {
	return m.invalidated.Load()
}

func (m *Connection) GetMetadata() apiModel.PlcConnectionMetadata {
	return m.metadata
}

func (m *Connection) ReadRequestBuilder() apiModel.PlcReadRequestBuilder {
	return spiModel.NewDefaultPlcReadRequestBuilder(
		m.tagHandler, NewReader(m, append(m._options, options.WithCustomLogger(m.log))...))
}

func (m *Connection) WriteRequestBuilder() apiModel.PlcWriteRequestBuilder {
	return spiModel.NewDefaultPlcWriteRequestBuilder(
		m.tagHandler, m.valueHandler, NewWriter(m, options.WithCustomLogger(m.log)))
}

func (m *Connection) SubscriptionRequestBuilder() apiModel.PlcSubscriptionRequestBuilder {
	return spiModel.NewDefaultPlcSubscriptionRequestBuilder(
		m.tagHandler,
		m.valueHandler,
		NewSubscriber(
			m,
			append(m._options, options.WithCustomLogger(m.log))...,
		),
	)
}

func (m *Connection) BrowseRequestBuilder() apiModel.PlcBrowseRequestBuilder {
	return spiModel.NewDefaultPlcBrowseRequestBuilder(m.tagHandler,
		NewBrowser(m, m.messageCodec, append(m._options, options.WithCustomLogger(m.log))...))
}

func (m *Connection) UnsubscriptionRequestBuilder() apiModel.PlcUnsubscriptionRequestBuilder {
	// KNX has no wire-level subscribe, the handles carry the subscriber they belong to,
	// so the default builder is all we need here.
	return spiModel.NewDefaultPlcUnsubscriptionRequestBuilder()
}

func (m *Connection) GetTransportInstance() transports.TransportInstance {
	if mc, ok := m.messageCodec.(spi.TransportInstanceExposer); ok {
		return mc.GetTransportInstance()
	}
	return nil
}

func (m *Connection) GetPlcTagHandler() spi.PlcTagHandler {
	return m.tagHandler
}

func (m *Connection) GetPlcValueHandler() spi.PlcValueHandler {
	return m.valueHandler
}

func ByteArrayToString(data []byte, separator string) string {
	var sb strings.Builder
	if data != nil {
		for i, element := range data {
			sb.WriteString(strconv.Itoa(int(element)))
			if i < (len(data) - 1) {
				sb.WriteString(separator)
			}
		}
	}
	return sb.String()
}

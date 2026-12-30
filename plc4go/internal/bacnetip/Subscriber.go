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

package bacnetip

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	apiValues "github.com/apache/plc4x/plc4go/pkg/api/values"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/bacnetip/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/errors"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/utils"
	spiValues "github.com/apache/plc4x/plc4go/spi/values"
)

// Subscriber drives BACnet COV (Change-of-Value) subscriptions: it issues
// SubscribeCOV requests on Subscribe, re-issues them at lifetime/2 when the
// connection's refresh loop calls refreshDue, fans incoming UnconfirmedCOVNotification /
// ConfirmedCOVNotification APDUs out to registered consumers, and tears
// everything down on Unsubscribe.
//
//go:generate go tool plc4xGenerator -type=Subscriber
type Subscriber struct {
	connection *Connection
	// consumers is written by Register and Unregister on the application's goroutines and read
	// for every COV notification the codec delivers: consumersMutex guards it.
	consumers      map[*spiModel.DefaultPlcConsumerRegistration]apiModel.PlcSubscriptionEventConsumer `hasLocker:"consumersMutex"`
	consumersMutex sync.RWMutex

	// handles indexes active SubscriptionHandles by their subscriberProcessId so
	// incoming COV notifications can be routed in O(1).
	handles   map[uint32]*SubscriptionHandle `hasLocker:"handlesMu"`
	handlesMu sync.RWMutex

	wg sync.WaitGroup `ignore:"true"`

	log      zerolog.Logger       `ignore:"true"`
	_options []options.WithOption // Used to pass them downstream
}

func NewSubscriber(connection *Connection, _options ...options.WithOption) *Subscriber {
	logger := options.ExtractCustomLoggerOrDefaultToGlobal(_options...)
	s := &Subscriber{
		connection: connection,
		consumers:  make(map[*spiModel.DefaultPlcConsumerRegistration]apiModel.PlcSubscriptionEventConsumer),
		handles:    make(map[uint32]*SubscriptionHandle),

		log:      logger,
		_options: _options,
	}
	return s
}

// Subscribe issues one BACnet SubscribeCOV request per requested tag. The
// per-tag lifetime is taken from Connection.configuration.CovLifetimeSeconds;
// a value of 0 means "indefinite" per BACnet semantics.
func (m *Subscriber) Subscribe(ctx context.Context, subscriptionRequest apiModel.PlcSubscriptionRequest) <-chan apiModel.PlcSubscriptionRequestResult {
	result := make(chan apiModel.PlcSubscriptionRequestResult, 1)
	m.wg.Go(func() {
		internalReq := subscriptionRequest.(*spiModel.DefaultPlcSubscriptionRequest)
		m.connection.addSubscriber(m)

		lifetime := m.connection.configuration.CovLifetimeSeconds
		responseCodes := map[string]apiModel.PlcResponseCode{}
		subscriptionValues := map[string]apiModel.PlcSubscriptionHandle{}

		for _, tagName := range internalReq.GetTagNames() {
			if err := ctx.Err(); err != nil {
				utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcSubscriptionRequestResult(subscriptionRequest, nil, err))
				return
			}
			tag, ok := internalReq.GetTag(tagName).(BacNetPlcTag)
			if !ok {
				responseCodes[tagName] = apiModel.PlcResponseCode_INVALID_ADDRESS
				continue
			}
			processId := m.connection.nextCovProcessId.Add(1)
			handle := NewSubscriptionHandle(
				m, tagName, tag,
				internalReq.GetType(tagName),
				internalReq.GetInterval(tagName),
			)
			handle.subscriberProcessId = processId
			if tag.GetObjectId().ObjectIdType != nil {
				handle.monitoredObjectId = *tag.GetObjectId().ObjectIdType
			}
			handle.monitoredInstance = tag.GetObjectId().ObjectIdInstance
			handle.lifetimeSec = lifetime

			code := m.sendSubscribeCOV(ctx, handle, lifetime, false)
			responseCodes[tagName] = code
			subscriptionValues[tagName] = handle.DefaultPlcSubscriptionHandle

			if code == apiModel.PlcResponseCode_OK {
				m.storeHandle(handle)
			}
		}

		utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcSubscriptionRequestResult(
			subscriptionRequest,
			spiModel.NewDefaultPlcSubscriptionResponse(
				subscriptionRequest,
				responseCodes,
				subscriptionValues,
				append(m._options, options.WithCustomLogger(m.log))...,
			),
			nil,
		))
	})
	return result
}

// Unsubscribe sends a SubscribeCOV cancellation (no issueConfirmedNotifications
// and no lifetime, ASHRAE 135 13.14.1) for each handle in the unsubscription
// request, then drops the handle from
// the routing map so further notifications are silently ignored. The handle is
// dropped whatever the device answers, so it is no longer refreshed; a
// cancellation the device did not acknowledge (Error, Reject, Abort, timeout)
// is reported in the result's error, as the device may hold the subscription
// until its lifetime ends.
func (m *Subscriber) Unsubscribe(ctx context.Context, unsubscriptionRequest apiModel.PlcUnsubscriptionRequest) <-chan apiModel.PlcUnsubscriptionRequestResult {
	result := make(chan apiModel.PlcUnsubscriptionRequestResult, 1)
	m.wg.Go(func() {
		req, ok := unsubscriptionRequest.(*spiModel.DefaultPlcUnsubscriptionRequest)
		if !ok {
			utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcUnsubscriptionRequestResult(unsubscriptionRequest, nil, errors.New("unsupported unsubscription request type")))
			return
		}
		var failed []string
		for _, handle := range req.GetSubscriptionHandles() {
			bh := m.findHandle(handle)
			if bh == nil {
				continue
			}
			bh.mu.Lock()
			bh.cancelled = true
			code := m.sendSubscribeCOV(ctx, bh, 0, true)
			bh.mu.Unlock()
			m.removeHandle(bh.subscriberProcessId)
			if code != apiModel.PlcResponseCode_OK {
				failed = append(failed, fmt.Sprintf("%s (process id %d): %s", bh.tagName, bh.subscriberProcessId, code))
			}
		}
		var err error
		if len(failed) > 0 {
			err = errors.Errorf("COV cancellation not acknowledged for %s", strings.Join(failed, ", "))
		}
		utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcUnsubscriptionRequestResult(unsubscriptionRequest, nil, err))
	})
	return result
}

// refreshDue re-issues SubscribeCOV for every handle whose lifetime is half
// used up, so the device keeps the subscription alive past its lifetime. A
// failed refresh is retried after a tenth of the lifetime (at least a second),
// not on every call. Handles with lifetime 0 never expire and are skipped.
func (m *Subscriber) refreshDue(ctx context.Context, now time.Time) {
	m.handlesMu.RLock()
	handles := make([]*SubscriptionHandle, 0, len(m.handles))
	for _, h := range m.handles {
		handles = append(handles, h)
	}
	m.handlesMu.RUnlock()

	for _, h := range handles {
		if ctx.Err() != nil {
			return
		}
		h.mu.Lock()
		if h.cancelled || h.lifetimeSec == 0 || now.Before(h.retryAt) ||
			now.Sub(h.lastIssuedAt) < time.Duration(h.lifetimeSec)*time.Second/2 {
			h.mu.Unlock()
			continue
		}
		if code := m.sendSubscribeCOV(ctx, h, h.lifetimeSec, false); code != apiModel.PlcResponseCode_OK {
			h.retryAt = now.Add(max(time.Duration(h.lifetimeSec)*time.Second/10, time.Second))
			m.log.Debug().
				Uint32("processId", h.subscriberProcessId).
				Str("tagName", h.tagName).
				Stringer("responseCode", code).
				Msg("COV refresh failed")
		}
		h.mu.Unlock()
	}
}

// sendSubscribeCOV builds and dispatches a single SubscribeCOV confirmed
// request. Returns the plc4go response code derived from the SimpleAck/Error
// reply. cancel sends the cancellation form, which leaves out both
// issueConfirmedNotifications and lifetime; lifetime=0 is not a cancellation
// but an indefinite subscription.
func (m *Subscriber) sendSubscribeCOV(ctx context.Context, handle *SubscriptionHandle, lifetime uint32, cancel bool) apiModel.PlcResponseCode {
	tag, ok := handle.tag.(BacNetPlcTag)
	if !ok || tag == nil {
		return apiModel.PlcResponseCode_INVALID_ADDRESS
	}
	subscriberProcessId := readWriteModel.CreateBACnetContextTagUnsignedInteger(0, uint(handle.subscriberProcessId))
	monitoredObject := readWriteModel.CreateBACnetContextTagObjectIdentifier(1, tag.GetObjectId().getId(), tag.GetObjectId().ObjectIdInstance)
	var issueConfirmed readWriteModel.BACnetContextTagBoolean
	var lifetimeTag readWriteModel.BACnetContextTagUnsignedInteger
	if !cancel {
		issueConfirmed = readWriteModel.CreateBACnetContextTagBoolean(2, handle.confirmedNotifications)
		lifetimeTag = readWriteModel.CreateBACnetContextTagUnsignedInteger(3, uint(lifetime))
	}

	serviceRequest := readWriteModel.NewBACnetConfirmedServiceRequestSubscribeCOV(
		0, subscriberProcessId, monitoredObject, issueConfirmed, lifetimeTag,
	)
	invokeId := m.connection.invokeIdGenerator.getAndIncrement()
	apdu := readWriteModel.NewAPDUConfirmedRequest(
		false, false, m.connection.driverContext.acceptsSegmentedResponses(),
		m.connection.driverContext.maxSegmentsAccepted,
		m.connection.driverContext.maxApduLengthAccepted,
		invokeId, nil, nil,
		serviceRequest, nil, nil,
	)

	// Synchronous round-trip: we block until SendRequest dispatches the
	// SimpleAck back through the codec, waiting up to apdu-timeout-ms per
	// attempt and retrying up to apdu-retries times.
	done := make(chan apiModel.PlcResponseCode, 1)
	err := sendConfirmedWithRetries(ctx, m.connection.messageCodec, "subscribe-cov", wrapAPDU(apdu, true, m.connection.routedDest),
		m.connection.driverContext,
		func(message spi.Message) bool {
			return m.acceptsResponse(message, invokeId)
		},
		func(message spi.Message) error {
			apduResp := message.(readWriteModel.BVLC).(interface{ GetNpdu() readWriteModel.NPDU }).GetNpdu().GetApdu()
			done <- m.classifyResponse(apduResp)
			return nil
		},
		func(err error) error {
			done <- apiModel.PlcResponseCode_REQUEST_TIMEOUT
			return nil
		},
	)
	if err != nil {
		m.log.Debug().Err(err).Msg("error sending SubscribeCOV")
		return apiModel.PlcResponseCode_REMOTE_ERROR
	}
	select {
	case code := <-done:
		if code == apiModel.PlcResponseCode_OK {
			handle.lastIssuedAt = time.Now()
		}
		return code
	case <-ctx.Done():
		return apiModel.PlcResponseCode_REQUEST_TIMEOUT
	}
}

// classifyResponse maps a SubscribeCOV reply APDU to a plc4go response code.
func (m *Subscriber) classifyResponse(apdu readWriteModel.APDU) apiModel.PlcResponseCode {
	switch apdu := apdu.(type) {
	case readWriteModel.APDUSimpleAck:
		return apiModel.PlcResponseCode_OK
	case readWriteModel.APDUError:
		return mapErrorAPDU(apdu, m.log)
	case readWriteModel.APDUReject:
		return apiModel.PlcResponseCode_INVALID_DATA
	case readWriteModel.APDUAbort:
		reason := apdu.GetAbortReason().GetValue()
		if reason == readWriteModel.BACnetAbortReason_SEGMENTATION_NOT_SUPPORTED {
			return apiModel.PlcResponseCode_UNSUPPORTED
		}
		return apiModel.PlcResponseCode_INTERNAL_ERROR
	default:
		return apiModel.PlcResponseCode_REMOTE_ERROR
	}
}

func (m *Subscriber) acceptsResponse(message spi.Message, invokeId uint8) bool {
	bvlc, ok := message.(readWriteModel.BVLC)
	if !ok {
		return false
	}
	npduRetriever, ok := bvlc.(interface{ GetNpdu() readWriteModel.NPDU })
	if !ok {
		return false
	}
	npdu := npduRetriever.GetNpdu()
	if npdu.GetControl().GetMessageTypeFieldPresent() {
		return false
	}
	got, err := getInvokeIdFromApdu(npdu.GetApdu())
	if err != nil {
		return false
	}
	return got == invokeId
}

// HandleConfirmedCOVNotification is invoked by Connection's message loop when a
// ConfirmedCOVNotification APDU arrives. It looks up the SubscriptionHandle by
// subscriber-process-id and monitored object (notificationHandle) and fans out a
// SubscriptionEvent to every consumer registered against that handle. The caller
// is responsible for sending the APDUSimpleAck reply back to the publisher.
func (m *Subscriber) HandleConfirmedCOVNotification(req readWriteModel.BACnetConfirmedServiceRequestConfirmedCOVNotification) {
	handle := m.notificationHandle("Confirmed", req.GetSubscriberProcessIdentifier(), req.GetMonitoredObjectIdentifier())
	if handle == nil {
		return
	}
	m.dispatchNotification(handle, req.GetListOfValues())
}

// HandleUnconfirmedCOVNotification mirrors HandleConfirmedCOVNotification for
// the unconfirmed variant. No reply is sent.
func (m *Subscriber) HandleUnconfirmedCOVNotification(req readWriteModel.BACnetUnconfirmedServiceRequestUnconfirmedCOVNotification) {
	handle := m.notificationHandle("Unconfirmed", req.GetSubscriberProcessIdentifier(), req.GetMonitoredObjectIdentifier())
	if handle == nil {
		return
	}
	m.dispatchNotification(handle, req.GetListOfValues())
}

// notificationHandle returns the handle a COV notification is for: the one with its subscriber
// process id that also monitors the notification's object, or nil.
//
// The process id alone does not identify the subscription. The ids restart at 1 with every
// connection, so a device that still holds a subscription an earlier connection made (until its
// lifetime runs out) keeps notifying the same address with an id this connection has since given
// to another object, and a socket left unconnected (foreign-device registration) hears every
// device, not only its own. A notification for another object is dropped instead of being
// reported as the value of the handle's tag.
func (m *Subscriber) notificationHandle(kind string, processIdentifier readWriteModel.BACnetContextTagUnsignedInteger, monitored readWriteModel.BACnetContextTagObjectIdentifier) *SubscriptionHandle {
	var processId uint32
	if processIdentifier != nil {
		processId = uint32(processIdentifier.GetPayload().GetActualValue())
	}
	handle := m.lookupHandle(processId)
	if handle == nil {
		m.log.Debug().Uint32("processId", processId).Msgf("%s COV notification for unknown subscriber", kind)
		return nil
	}
	if !handle.monitors(monitored) {
		event := m.log.Debug().Uint32("processId", processId).Str("tagName", handle.tagName)
		if monitored != nil {
			event = event.Uint16("objectType", objectIdentifierType(monitored)).Uint32("instance", monitored.GetInstanceNumber())
		}
		event.Msgf("%s COV notification for an object this subscription does not monitor", kind)
		return nil
	}
	return handle
}

// monitors reports whether monitored is the object this handle subscribed to, compared the way
// SubscribeCOV encoded it (raw object type, proprietary types included, and instance).
func (h *SubscriptionHandle) monitors(monitored readWriteModel.BACnetContextTagObjectIdentifier) bool {
	tag, ok := h.tag.(BacNetPlcTag)
	if !ok || tag == nil || monitored == nil {
		return false
	}
	id := tag.GetObjectId()
	if id.ObjectIdType == nil && id.ObjectIdTypeProprietary == nil {
		return false
	}
	return objectIdentifierType(monitored) == id.getId() && monitored.GetInstanceNumber() == id.ObjectIdInstance
}

// objectIdentifierType is the raw object type of an object identifier: the proprietary type
// number for a vendor-proprietary type.
func objectIdentifierType(id readWriteModel.BACnetContextTagObjectIdentifier) uint16 {
	if payload := id.GetPayload(); payload.GetIsProprietary() {
		return payload.GetProprietaryValue()
	}
	return uint16(id.GetObjectType())
}

// dispatchNotification converts the list of (property, value) pairs into a
// PlcValue and pushes a SubscriptionEvent to every consumer that's registered
// against this handle, and to no other.
func (m *Subscriber) dispatchNotification(handle *SubscriptionHandle, listOfValues readWriteModel.BACnetPropertyValues) {
	values := map[string]apiValues.PlcValue{}
	propertyValues := listOfValues.GetData()
	if len(propertyValues) == 0 {
		values[handle.tagName] = spiValues.NewPlcNULL()
	} else {
		// COV reports a list of (property, value, optional-priority) tuples.
		// We surface the PresentValue if it's in the list (the common case),
		// otherwise the first value.
		picked := propertyValues[0]
		for _, pv := range propertyValues {
			if pv.GetPropertyIdentifier().GetValue() == readWriteModel.BACnetPropertyIdentifier_PRESENT_VALUE {
				picked = pv
				break
			}
		}
		// A BACnetConstructedDataElement holds the value in exactly one of three
		// fields depending on how the publisher framed it: ApplicationTag (e.g.
		// Real for AnalogInput), ConstructedData (nested typed value), or
		// ContextTag (context-specific encoding). Pick whichever is populated.
		element := picked.GetPropertyValue()
		switch {
		case element == nil:
			values[handle.tagName] = spiValues.NewPlcNULL()
		case element.GetApplicationTag() != nil:
			values[handle.tagName] = appTagToPlcValue(element.GetApplicationTag())
		case element.GetConstructedData() != nil:
			values[handle.tagName] = constructedDataToPlcValue(element.GetConstructedData())
		default:
			values[handle.tagName] = spiValues.NewPlcNULL()
		}
	}
	codes := map[string]apiModel.PlcResponseCode{handle.tagName: apiModel.PlcResponseCode_OK}
	tags := map[string]apiModel.PlcTag{handle.tagName: handle.tag.(apiModel.PlcTag)}
	types := map[string]apiModel.PlcSubscriptionType{handle.tagName: handle.subscriptionType}
	intervals := map[string]time.Duration{handle.tagName: handle.interval}
	event := NewSubscriptionEvent(tags, types, intervals, codes, map[string]string{}, map[string]string{}, values)
	for _, consumer := range m.consumerSnapshot(handle) {
		consumer(&event)
	}
}

// consumerSnapshot copies the consumers registered for handle, so they are called without the
// lock held: a consumer may (un)register consumers while it is called. A registration names the
// handle either as the *SubscriptionHandle (handle.Register, which pre-registered consumers use)
// or as the handle the subscription response returned, its embedded DefaultPlcSubscriptionHandle.
func (m *Subscriber) consumerSnapshot(handle *SubscriptionHandle) []apiModel.PlcSubscriptionEventConsumer {
	m.consumersMutex.RLock()
	defer m.consumersMutex.RUnlock()
	var consumers []apiModel.PlcSubscriptionEventConsumer
	for registration, consumer := range m.consumers {
		if registersFor(registration, handle) {
			consumers = append(consumers, consumer)
		}
	}
	return consumers
}

// registersFor reports whether registration lists handle.
func registersFor(registration *spiModel.DefaultPlcConsumerRegistration, handle *SubscriptionHandle) bool {
	for _, registered := range registration.GetSubscriptionHandles() {
		switch registered := registered.(type) {
		case *SubscriptionHandle:
			if registered == handle {
				return true
			}
		case *spiModel.DefaultPlcSubscriptionHandle:
			if registered == handle.DefaultPlcSubscriptionHandle {
				return true
			}
		}
	}
	return false
}

// storeHandle / removeHandle / lookupHandle / findHandle: process-id-indexed
// table for COV notification routing.

func (m *Subscriber) storeHandle(handle *SubscriptionHandle) {
	m.handlesMu.Lock()
	defer m.handlesMu.Unlock()
	m.handles[handle.subscriberProcessId] = handle
}

func (m *Subscriber) removeHandle(processId uint32) {
	m.handlesMu.Lock()
	defer m.handlesMu.Unlock()
	delete(m.handles, processId)
}

func (m *Subscriber) lookupHandle(processId uint32) *SubscriptionHandle {
	m.handlesMu.RLock()
	defer m.handlesMu.RUnlock()
	return m.handles[processId]
}

// activeHandleCount reports the number of currently registered subscription
// handles (feeds Connection.ActiveSubscriptionCount).
func (m *Subscriber) activeHandleCount() int {
	m.handlesMu.RLock()
	defer m.handlesMu.RUnlock()
	return len(m.handles)
}

// findHandle locates the SubscriptionHandle that owns the given
// apiModel.PlcSubscriptionHandle (returned earlier in the Subscribe response).
// Used by Unsubscribe which only has the api-level handle in hand.
func (m *Subscriber) findHandle(needle apiModel.PlcSubscriptionHandle) *SubscriptionHandle {
	m.handlesMu.RLock()
	defer m.handlesMu.RUnlock()
	for _, h := range m.handles {
		if h.DefaultPlcSubscriptionHandle == needle {
			return h
		}
	}
	return nil
}

func (m *Subscriber) Register(consumer apiModel.PlcSubscriptionEventConsumer, handles []apiModel.PlcSubscriptionHandle) apiModel.PlcConsumerRegistration {
	consumerRegistration := spiModel.NewDefaultPlcConsumerRegistration(m, consumer, handles...)
	m.consumersMutex.Lock()
	defer m.consumersMutex.Unlock()
	m.consumers[consumerRegistration.(*spiModel.DefaultPlcConsumerRegistration)] = consumer
	return consumerRegistration
}

func (m *Subscriber) Unregister(registration apiModel.PlcConsumerRegistration) {
	m.consumersMutex.Lock()
	defer m.consumersMutex.Unlock()
	delete(m.consumers, registration.(*spiModel.DefaultPlcConsumerRegistration))
}

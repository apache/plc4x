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

package ads

import (
	"context"
	"encoding/binary"
	"math"
	"runtime/debug"
	"slices"
	"time"

	dirverModel "github.com/apache/plc4x/plc4go/internal/ads/model"
	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	"github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/errors"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

func (m *Connection) SubscriptionRequestBuilder() apiModel.PlcSubscriptionRequestBuilder {
	return spiModel.NewDefaultPlcSubscriptionRequestBuilder(m.GetPlcTagHandler(), m.GetPlcValueHandler(), m)
}

func (m *Connection) UnsubscriptionRequestBuilder() apiModel.PlcUnsubscriptionRequestBuilder {
	return spiModel.NewDefaultPlcUnsubscriptionRequestBuilder()
}

func (m *Connection) Subscribe(ctx context.Context, subscriptionRequest apiModel.PlcSubscriptionRequest) <-chan apiModel.PlcSubscriptionRequestResult {
	defaultSubscriptionRequest := subscriptionRequest.(*spiModel.DefaultPlcSubscriptionRequest)

	// An interval the device cannot take refuses the whole request before anything is added on
	// the device, as in the Java driver.
	for _, tagName := range subscriptionRequest.GetTagNames() {
		if _, err := notificationTime(defaultSubscriptionRequest.GetInterval(tagName)); err != nil {
			resultChan := make(chan apiModel.PlcSubscriptionRequestResult, 1)
			resultChan <- spiModel.NewDefaultPlcSubscriptionRequestResult(subscriptionRequest, nil, errors.Wrapf(err, "tag %s", tagName))
			return resultChan
		}
	}

	// Subscription requests are unfortunately now supported as multi-item requests,
	// so we have to send one subscription request for every tag.
	// Prepare the subscription requests, by ensuring any symbolic tags are correctly resolved
	// and splitting them up into single-tag requests.
	subSubscriptionRequests := map[string]apiModel.PlcSubscriptionRequest{}
	subResults := map[string]apiModel.PlcSubscriptionRequestResult{}
	// Iterate over all requests and add the result-channels to the list
	for _, tagName := range subscriptionRequest.GetTagNames() {
		tag := subscriptionRequest.GetTag(tagName)
		var directTag dirverModel.DirectPlcTag
		switch tag.(type) {
		case dirverModel.DirectPlcTag:
			directTag = tag.(dirverModel.DirectPlcTag)
		case dirverModel.SymbolicPlcTag:
			symbolicTag := tag.(dirverModel.SymbolicPlcTag)
			directTagPtr, err := m.driverContext.getDirectTagForSymbolTag(symbolicTag)
			if err != nil {
				m.log.Warn().Err(err).Str("tagName", tagName).Msg("error resolving symbolic tag for subscription")
				subResults[tagName] = spiModel.NewDefaultPlcSubscriptionRequestResult(subscriptionRequest, nil, errors.Wrap(err, "error resolving symbolic tag"))
				continue
			}
			directTag = *directTagPtr
		default:
			subResults[tagName] = spiModel.NewDefaultPlcSubscriptionRequestResult(subscriptionRequest, nil, errors.New("invalid tag type"))
			continue
		}

		subscriptionType := defaultSubscriptionRequest.GetType(tagName)
		interval := defaultSubscriptionRequest.GetInterval(tagName)
		preRegisteredConsumers := defaultSubscriptionRequest.GetPreRegisteredConsumers(tagName)
		subSubscriptionRequests[tagName] = spiModel.NewDefaultPlcSubscriptionRequest(
			m,
			[]string{tagName},
			map[string]apiModel.PlcSubscriptionTag{tagName: directTag},
			map[string]apiModel.PlcSubscriptionType{tagName: subscriptionType},
			map[string]time.Duration{tagName: interval},
			map[string][]apiModel.PlcSubscriptionEventConsumer{tagName: preRegisteredConsumers},
		)
	}

	// If this is a single item request with a successfully resolved tag, we can take a shortcut.
	// (Indexing by the request's first tag name would be wrong here: with multiple tags where
	// all but one failed resolution, the surviving entry is not necessarily the first tag.)
	if len(subSubscriptionRequests) == 1 && len(subscriptionRequest.GetTagNames()) == 1 {
		tagName := subscriptionRequest.GetTagNames()[0]
		subSubscriptionRequest := subSubscriptionRequests[tagName]
		return m.subscribe(ctx, subSubscriptionRequest)
	}

	// Create a new result-channel, which completes as soon as all sub-requests are done.
	// The sub-requests are executed sequentially in request order: each is a single
	// round-trip anyway, and it keeps the order of the requests on the wire deterministic.
	globalResultChannel := make(chan apiModel.PlcSubscriptionRequestResult, 1)
	m.wg.Go(func() {
		defer func() {
			if err := recover(); err != nil {
				m.log.Error().
					Str("stack", string(debug.Stack())).
					Interface("err", err).
					Msg("panic-ed")
			}
		}()
		for _, tagName := range subscriptionRequest.GetTagNames() {
			subSubscriptionRequest, ok := subSubscriptionRequests[tagName]
			if !ok {
				// Tag resolution failed; its error result is already recorded in subResults.
				continue
			}
			select {
			case <-ctx.Done():
				utils.DeliverResult(m.log, globalResultChannel, spiModel.NewDefaultPlcSubscriptionRequestResult(subscriptionRequest, nil, ctx.Err()))
				return
			case subResult := <-m.subscribe(ctx, subSubscriptionRequest):
				subResults[tagName] = subResult
			}
		}
		// As soon as all are done, process the results
		result := m.processSubscriptionResponses(ctx, subscriptionRequest, subResults)
		// Return the final result
		utils.DeliverResult(m.log, globalResultChannel, result)
	})

	return globalResultChannel
}

// maxNotificationTime is the longest time an AddDeviceNotification can carry: its cycle time and
// maximum delay are 32-bit fields in units of 100 ns, so about 429 s.
const maxNotificationTime = time.Duration(math.MaxUint32) * 100 * time.Nanosecond

// notificationTime converts a time into the units of the cycle time and the maximum delay of an
// AddDeviceNotification: 100 ns, as TwinCAT 2 and 3 read them (GH-2917), not milliseconds. A time
// the field cannot hold is an error. (Both fields are times only in the transmission modes the
// driver sends, CYCLIC and ON_CHANGE: in the two "in context" modes the cycle time field carries
// a task context number.)
func notificationTime(interval time.Duration) (uint32, error) {
	if interval < 0 || interval > maxNotificationTime {
		return 0, errors.Errorf("an ADS notification interval must be between 0 and %s, not %s", maxNotificationTime, interval)
	}
	return uint32(interval / 100), nil
}

func (m *Connection) subscribe(ctx context.Context, subscriptionRequest apiModel.PlcSubscriptionRequest) <-chan apiModel.PlcSubscriptionRequestResult {
	responseChan := make(chan apiModel.PlcSubscriptionRequestResult, 1)
	m.wg.Go(func() {
		defer func() {
			if err := recover(); err != nil {
				utils.DeliverResult(m.log, responseChan, spiModel.NewDefaultPlcSubscriptionRequestResult(subscriptionRequest, nil, errors.Errorf("panic-ed %v. Stack: %s", err, debug.Stack())))
			}
		}()
		// At this point we are sure to only have single item direct tag requests.
		tagName := subscriptionRequest.GetTagNames()[0]
		directTag := subscriptionRequest.GetTag(tagName).(dirverModel.DirectPlcTag)
		if directTag.DataType == nil {
			dataType, ok := m.driverContext.lookupDataType(directTag.ValueType.String())
			if !ok {
				utils.DeliverResult(m.log, responseChan, spiModel.NewDefaultPlcSubscriptionRequestResult(
					subscriptionRequest,
					nil,
					errors.Errorf("no entry for data type %s of tag %s in the data type table", directTag.ValueType, tagName),
				))
				return
			}
			directTag.DataType = dataType
		}

		// The requested interval is the device's cycle time for checking the value; 0 leaves the
		// check cycle to the device.
		cycleTime, err := notificationTime(subscriptionRequest.(*spiModel.DefaultPlcSubscriptionRequest).GetInterval(tagName))
		if err != nil {
			utils.DeliverResult(m.log, responseChan, spiModel.NewDefaultPlcSubscriptionRequestResult(
				subscriptionRequest,
				nil,
				errors.Wrapf(err, "tag %s", tagName),
			))
			return
		}
		// As in plc4j: a cyclic subscription is reported every cycle time, any other kind when
		// the value changes, checked every cycle time.
		transmissionMode := model.AdsTransMode_ON_CHANGE
		if subscriptionRequest.(*spiModel.DefaultPlcSubscriptionRequest).GetType(tagName) == apiModel.SubscriptionCyclic {
			transmissionMode = model.AdsTransMode_CYCLIC
		}
		response, err := m.ExecuteAdsAddDeviceNotificationRequest(ctx, directTag.IndexGroup, directTag.IndexOffset, directTag.DataType.GetSize(), transmissionMode, 0, cycleTime)
		if err != nil {
			utils.DeliverResult(m.log, responseChan, spiModel.NewDefaultPlcSubscriptionRequestResult(
				subscriptionRequest,
				nil,
				err,
			))
			return
		}
		if result := response.GetResult(); result != model.ReturnCode_OK {
			utils.DeliverResult(m.log, responseChan, spiModel.NewDefaultPlcSubscriptionRequestResult(
				subscriptionRequest,
				nil,
				errors.Errorf("the device refused the notification for tag %s: %s", tagName, result),
			))
			return
		}
		// Create a new subscription handle, and store it together with the returned ADS handle
		// before the caller gets it, so that it can be unsubscribed straight away.
		subscriptionHandle := dirverModel.NewAdsSubscriptionHandle(
			m,
			tagName,
			directTag,
			append(m._options, options.WithCustomLogger(m.log))...,
		)
		m.subscriptionsMutex.Lock()
		m.subscriptions[response.GetNotificationHandle()] = subscriptionHandle
		m.subscriptionsMutex.Unlock()
		utils.DeliverResult(m.log, responseChan, spiModel.NewDefaultPlcSubscriptionRequestResult(
			subscriptionRequest,
			spiModel.NewDefaultPlcSubscriptionResponse(
				subscriptionRequest,
				map[string]apiModel.PlcResponseCode{tagName: apiModel.PlcResponseCode_OK},
				map[string]apiModel.PlcSubscriptionHandle{tagName: subscriptionHandle},
				append(m._options, options.WithCustomLogger(m.log))...,
			),
			nil,
		))
	})
	return responseChan
}

func (m *Connection) processSubscriptionResponses(_ context.Context, subscriptionRequest apiModel.PlcSubscriptionRequest, subscriptionResults map[string]apiModel.PlcSubscriptionRequestResult) apiModel.PlcSubscriptionRequestResult {
	if len(subscriptionResults) == 1 {
		m.log.Debug().Msg("We got only one response, no merging required")
		for tagName := range subscriptionResults {
			return subscriptionResults[tagName]
		}
	}

	m.log.Trace().Msg("Merging requests")
	responseCodes := map[string]apiModel.PlcResponseCode{}
	subscriptionHandles := map[string]apiModel.PlcSubscriptionHandle{}
	var collectedErrors []error
	for _, subscriptionResult := range subscriptionResults {
		if subErr := subscriptionResult.GetErr(); subErr != nil {
			m.log.Debug().Err(subErr).Msg("Error during subscription")
			collectedErrors = append(collectedErrors, subErr)
		} else if response := subscriptionResult.GetResponse(); response != nil {
			request := response.GetRequest()
			tagNames := request.GetTagNames()
			if len(tagNames) > 1 {
				m.log.Error().Int("numberOfTags", len(tagNames)).Msg("We should only get 1")
			}
			for _, tagName := range tagNames {
				handle, err := response.GetSubscriptionHandle(tagName)
				if err != nil {
					collectedErrors = append(collectedErrors, err)
					responseCodes[tagName] = apiModel.PlcResponseCode_REMOTE_ERROR
					subscriptionHandles[tagName] = nil
				} else {
					responseCodes[tagName] = response.GetResponseCode(tagName)
					subscriptionHandles[tagName] = handle
				}
			}
		}
	}
	var errResult error
	if err := errors.Join(collectedErrors...); err != nil {
		errResult = errors.Wrap(err, "while aggregating results")
	}
	return spiModel.NewDefaultPlcSubscriptionRequestResult(
		subscriptionRequest,
		spiModel.NewDefaultPlcSubscriptionResponse(
			subscriptionRequest,
			responseCodes,
			subscriptionHandles,
			append(m._options, options.WithCustomLogger(m.log))...,
		),
		errResult,
	)
}

func (m *Connection) handleIncomingDeviceNotificationRequest(deviceNotificationRequest model.AdsDeviceNotificationRequest) {
	for _, stampHeader := range deviceNotificationRequest.GetAdsStampHeaders() {
		for _, sample := range stampHeader.GetAdsNotificationSamples() {
			notificationHandle := sample.GetNotificationHandle()
			m.subscriptionsMutex.RLock()
			subscriptionHandler, ok := m.subscriptions[notificationHandle]
			m.subscriptionsMutex.RUnlock()
			if !ok {
				// Not one of this connection's: a TwinCAT 3 runtime also sends samples of
				// notifications that an earlier connection from the same net id left behind.
				continue
			}
			adsSubscriptionHandler, ok := subscriptionHandler.(*dirverModel.AdsSubscriptionHandle)
			if !ok {
				continue
			}

			// If no one is consuming, we don't need to waste effort in parsing.
			if adsSubscriptionHandler.GetNumConsumers() == 0 {
				continue
			}

			// Create a readBuffer containing the sample data. ADS is little endian, and the buffer
			// is not: without the byte order every multi-byte value would be read reversed.
			readBuffer := utils.NewReadBufferByteBased(sample.GetData(), utils.WithByteOrderForReadBufferByteBased(binary.LittleEndian))

			// Parse the data according to theÏ type data stored in the tag
			directTag := adsSubscriptionHandler.GetDirectTag()
			plcValue, err := m.parsePlcValue(directTag.DataType, directTag.DataType.GetArrayInfo(), readBuffer)
			if err != nil {
				continue
			}

			// Publish the parsed value to the subscribers.
			adsSubscriptionHandler.PublishPlcValue(plcValue)
		}
	}
}

func (m *Connection) Unsubscribe(ctx context.Context, unsubscriptionRequest apiModel.PlcUnsubscriptionRequest) <-chan apiModel.PlcUnsubscriptionRequestResult {
	result := make(chan apiModel.PlcUnsubscriptionRequestResult, 1)
	m.wg.Go(func() {
		defer func() {
			if err := recover(); err != nil {
				utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcUnsubscriptionRequestResult(unsubscriptionRequest, nil, errors.Errorf("panic-ed %v. Stack: %s", err, debug.Stack())))
			}
		}()
		request, ok := unsubscriptionRequest.(*spiModel.DefaultPlcUnsubscriptionRequest)
		if !ok {
			utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcUnsubscriptionRequestResult(unsubscriptionRequest, nil, errors.Errorf("unsupported unsubscription request type %T", unsubscriptionRequest)))
			return
		}
		// The request is handed to every subscriber its handles belong to, so this connection may
		// see it more than once; handles already removed are simply not found again.
		err := m.deleteNotifications(ctx, m.takeNotificationHandles(request.GetSubscriptionHandles()))
		utils.DeliverResult(m.log, result, spiModel.NewDefaultPlcUnsubscriptionRequestResult(
			unsubscriptionRequest,
			spiModel.NewDefaultPlcUnsubscriptionResponse(unsubscriptionRequest),
			err,
		))
	})
	return result
}

// takeNotificationHandles removes the given subscription handles from this connection and returns
// the device's notification handles that belonged to them, in ascending order.
func (m *Connection) takeNotificationHandles(subscriptionHandles []apiModel.PlcSubscriptionHandle) []uint32 {
	wanted := map[apiModel.PlcSubscriptionHandle]struct{}{}
	for _, subscriptionHandle := range subscriptionHandles {
		wanted[subscriptionHandle] = struct{}{}
	}
	m.subscriptionsMutex.Lock()
	defer m.subscriptionsMutex.Unlock()
	var notificationHandles []uint32
	for notificationHandle, subscriptionHandle := range m.subscriptions {
		if _, ok := wanted[subscriptionHandle]; ok {
			notificationHandles = append(notificationHandles, notificationHandle)
			delete(m.subscriptions, notificationHandle)
		}
	}
	slices.Sort(notificationHandles)
	return notificationHandles
}

// takeAllNotificationHandles removes every subscription from this connection and returns the
// device's notification handles, in ascending order.
func (m *Connection) takeAllNotificationHandles() []uint32 {
	m.subscriptionsMutex.Lock()
	defer m.subscriptionsMutex.Unlock()
	notificationHandles := make([]uint32, 0, len(m.subscriptions))
	for notificationHandle := range m.subscriptions {
		notificationHandles = append(notificationHandles, notificationHandle)
	}
	clear(m.subscriptions)
	slices.Sort(notificationHandles)
	return notificationHandles
}

// deleteNotifications deletes the given device notifications one at a time: TwinCAT 2 has no
// sum command for it (0xF086 answers 0x701 there). A handle the device no longer knows is not an
// error - TwinCAT 2 drops a client's notifications when its connection closes and answers 0x715,
// and a restarted runtime has none left and answers 0x714.
func (m *Connection) deleteNotifications(ctx context.Context, notificationHandles []uint32) error {
	var collectedErrors []error
	for _, notificationHandle := range notificationHandles {
		response, err := m.ExecuteAdsDeleteDeviceNotificationRequest(ctx, notificationHandle)
		if err != nil {
			collectedErrors = append(collectedErrors, errors.Wrapf(err, "error deleting notification %d", notificationHandle))
			continue
		}
		switch result := response.GetResult(); result {
		case model.ReturnCode_OK:
		case model.ReturnCode_ADSERR_DEVICE_NOTIFYHNDINVALID, model.ReturnCode_ADSERR_DEVICE_CLIENTUNKNOWN:
			m.log.Debug().Uint32("notificationHandle", notificationHandle).Stringer("result", result).Msg("notification already gone on the device")
		default:
			collectedErrors = append(collectedErrors, errors.Errorf("the device refused to delete notification %d: %s", notificationHandle, result))
		}
	}
	return errors.Join(collectedErrors...)
}

func (m *Connection) Register(consumer apiModel.PlcSubscriptionEventConsumer, handles []apiModel.PlcSubscriptionHandle) apiModel.PlcConsumerRegistration {
	return nil
}

func (m *Connection) Unregister(registration apiModel.PlcConsumerRegistration) {
}

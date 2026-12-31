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

package cbus

import (
	"context"
	"fmt"
	"maps"
	"runtime/debug"
	"sync"
	"time"

	"github.com/rs/zerolog"

	plc4go "github.com/apache/plc4x/plc4go/pkg/api"
	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	"github.com/apache/plc4x/plc4go/pkg/api/values"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/cbus/readwrite/model"
	_default "github.com/apache/plc4x/plc4go/spi/default"
	"github.com/apache/plc4x/plc4go/spi/errors"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

type Browser struct {
	_default.DefaultBrowser
	connection      plc4go.PlcConnection
	sequenceCounter uint8

	log zerolog.Logger
}

func NewBrowser(connection plc4go.PlcConnection, _options ...options.WithOption) *Browser {
	customLogger := options.ExtractCustomLoggerOrDefaultToGlobal(_options...)
	browser := &Browser{
		connection:      connection,
		sequenceCounter: 0,

		log: customLogger,
	}
	browser.DefaultBrowser = _default.NewDefaultBrowser(browser, _options...)
	return browser
}

func (m *Browser) BrowseQuery(ctx context.Context, interceptor func(result apiModel.PlcBrowseItem) bool, queryName string, query apiModel.PlcQuery) (responseCode apiModel.PlcResponseCode, queryResults []apiModel.PlcBrowseItem) {
	switch query := query.(type) {
	case *unitInfoQuery:
		return m.browseUnitInfo(ctx, interceptor, queryName, query)
	default:
		m.log.Warn().Type("query", query).Msg("unsupported query type supplied %T")
		return apiModel.PlcResponseCode_INVALID_ADDRESS, nil
	}
}

func (m *Browser) browseUnitInfo(ctx context.Context, interceptor func(result apiModel.PlcBrowseItem) bool, queryName string, query *unitInfoQuery) (responseCode apiModel.PlcResponseCode, queryResults []apiModel.PlcBrowseItem) {
	m.log.Trace().Msg("extract units")
	units, allUnits, err := m.extractUnits(ctx, query, m.getInstalledUnitAddressBytes)
	if err != nil {
		m.log.Error().Err(err).Msg("Error extracting units")
		return apiModel.PlcResponseCode_INTERNAL_ERROR, nil
	}
	attributes, allAttributes := m.extractAttributes(query)

	if allUnits {
		m.log.Info().Msg("Querying all (available) units")
	} else {
		m.log.Debug().Interface("units", units).Msg("Querying units")
	}
unitLoop:
	for _, unit := range units {
		unitLog := m.log.With().Interface("unit", unit).Logger()
		unitLog.Trace().Msg("checking unit")
		if err := ctx.Err(); err != nil {
			unitLog.Info().Err(err).Msg("Aborting scan at unit")
			return apiModel.PlcResponseCode_INVALID_ADDRESS, nil
		}
		unitAddress := unit.GetAddress()
		if !allUnits && allAttributes {
			m.log.Info().
				Uint8("unitAddress", unitAddress).
				Msg("Querying all attributes of unit")
		}
		level := zerolog.InfoLevel
		if allUnits {
			level = zerolog.DebugLevel
		}
		m.log.WithLevel(level).Uint8("unitAddress", unitAddress).Msg("Query unit")
		for _, attribute := range attributes {
			if err := ctx.Err(); err != nil {
				unitLog.Info().Err(err).Msg("Aborting scan at unit")
				return apiModel.PlcResponseCode_INVALID_ADDRESS, nil
			}
			if !allUnits && !allAttributes {
				m.log.Info().
					Uint8("unitAddress", unitAddress).
					Stringer("attribute", attribute).
					Msg("Querying attribute of unit")
			} else {
				m.log.WithLevel(level).Uint8("unitAddress", unitAddress).
					Stringer("attribute", attribute).
					Msg("unit unitAddress: Query attribute")
			}
			m.log.Trace().Msg("Building request")
			readTagName := fmt.Sprintf("%s/%d/%s", queryName, unitAddress, attribute)
			readRequest, _ := m.connection.ReadRequestBuilder().
				AddTag(readTagName, NewCALIdentifyTag(unit, nil /*TODO: add bridge support*/, attribute, 1)).
				Build()
			timeout := 5 * time.Second // TODO: do we want to keep this
			timeoutCtx, timeoutCancel := utils.WithNamedTimeout(ctx, "browse timeout", timeout)
			m.log.Trace().
				Stringer("readRequest", readRequest).
				Dur("timeout", timeout).
				Msg("Executing readRequest with timeout")
			requestResult := <-readRequest.Execute(timeoutCtx)
			m.log.Trace().Interface("requestResult", requestResult).Msg("got a response")
			timeoutCancel()
			if err := requestResult.GetErr(); err != nil {
				if allUnits || allAttributes {
					level = zerolog.TraceLevel
				}
				m.log.WithLevel(level).Err(err).
					Uint8("unitAddress", unitAddress).
					Stringer("attribute", attribute).
					Msg("unit unitAddress: Can't read attribute attribute")
				continue unitLoop
			}
			response := requestResult.GetResponse()
			if code := response.GetResponseCode(readTagName); code == apiModel.PlcResponseCode_NOT_FOUND {
				// The unit answered without data for this attribute (or confirmed without a reply): go on with
				// its next attribute.
				m.log.WithLevel(level).
					Uint8("unitAddress", unitAddress).
					Stringer("attribute", attribute).
					Msg("unit unitAddress: no data for attribute attribute")
				continue
			} else if code != apiModel.PlcResponseCode_OK {
				m.log.WithLevel(level).
					Uint8("unitAddress", unitAddress).
					Stringer("attribute", attribute).
					Stringer("code", code).
					Msg("unit unitAddress: error reading tag attribute. Code %s")
				continue unitLoop
			}
			queryResult := spiModel.NewDefaultPlcBrowseItem(
				NewCALIdentifyTag(unit, nil /*TODO: add bridge support*/, attribute, 1),
				queryName,
				"",
				true,
				false,
				false,
				nil,
				map[string]values.PlcValue{
					"CurrentValue": response.GetValue(readTagName),
				},
			)
			if interceptor != nil {
				m.log.Trace().Msg("forwarding query result to interceptor")
				interceptor(queryResult)
			}
			queryResults = append(queryResults, queryResult)
		}
	}
	return apiModel.PlcResponseCode_OK, queryResults
}

func (m *Browser) extractUnits(ctx context.Context, query *unitInfoQuery, getInstalledUnitAddressBytes func(ctx context.Context) (map[byte]any, error)) ([]readWriteModel.UnitAddress, bool, error) {
	if unitAddress := query.unitAddress; unitAddress != nil {
		return []readWriteModel.UnitAddress{unitAddress}, false, nil
	}

	// TODO: check if we still want the option to brute force all addresses
	installedUnitAddressBytes, err := getInstalledUnitAddressBytes(ctx)
	if err != nil {
		return nil, false, errors.New("Unable to get installed uints")
	}

	var units []readWriteModel.UnitAddress
	for i := 0; i <= 0xFF; i++ {
		unitAddressByte := byte(i)
		if _, ok := installedUnitAddressBytes[unitAddressByte]; ok {
			units = append(units, readWriteModel.NewUnitAddress(unitAddressByte))
		}
	}
	return units, true, nil
}

func (m *Browser) extractAttributes(query *unitInfoQuery) ([]readWriteModel.Attribute, bool) {
	if attribute := query.attribute; attribute != nil {
		return []readWriteModel.Attribute{*attribute}, false
	} else {
		var attributes []readWriteModel.Attribute
		for _, attribute := range readWriteModel.AttributeValues {
			attributes = append(attributes, attribute)
		}
		return attributes, true
	}
}

func (m *Browser) getInstalledUnitAddressBytes(ctx context.Context) (map[byte]any, error) {
	start := time.Now()
	defer func() {
		m.log.Debug().TimeDiff("duration", time.Now(), start).Msg("Ending unit address acquiring after duration")
	}()
	// We need to pre-subscribe to catch the 2 followup responses
	subscriptionRequest, err := m.connection.SubscriptionRequestBuilder().
		AddEventTagAddress("installationMMIMonitor", "mmimonitor/*/NETWORK_CONTROL").
		Build()
	if err != nil {
		return nil, errors.Wrap(err, "Error subscribing to the installation MMI")
	}
	subCtx, subCtxCancel := utils.WithNamedTimeout(ctx, "MMI subscribe timeout", 2*time.Second)
	defer subCtxCancel()
	subscriptionResult := <-subscriptionRequest.Execute(subCtx)
	if err := subscriptionResult.GetErr(); err != nil {
		return nil, errors.Wrap(err, "Error subscribing to the mmi")
	}
	response := subscriptionResult.GetResponse()
	if responseCode := response.GetResponseCode("installationMMIMonitor"); responseCode != apiModel.PlcResponseCode_OK {
		return nil, errors.Errorf("Got %s", responseCode)
	}
	subscriptionHandle, err := response.GetSubscriptionHandle("installationMMIMonitor")
	if err != nil {
		return nil, errors.Wrap(err, "Error getting the subscription handle")
	}
	build, err := m.connection.UnsubscriptionRequestBuilder().AddHandles(subscriptionHandle).Build()
	if err != nil {
		return nil, errors.Wrap(err, "Error building unsubscription request")
	}
	defer func() {
		unsubCtx, unsubCancel := utils.WithNamedTimeout(context.WithoutCancel(ctx), "MMI unsubscribe timeout", 2*time.Second)
		defer unsubCancel()
		select {
		case <-build.Execute(unsubCtx):
		case <-unsubCtx.Done():
		}
	}()

	var (
		resultMutex            sync.Mutex
		blockOffset0Received   bool
		blockOffset88Received  bool
		blockOffset176Received bool
		allBlocksDone          bool
		allBlocksReceived      = make(chan struct{})
		result                 = make(map[byte]any)
	)
	recordBlock := func(rootValue values.PlcValue, source string) {
		if rootValue == nil || !rootValue.IsStruct() {
			m.log.Warn().Str("source", source).Interface("rootValue", rootValue).Msg("Ignoring rootValue should be a struct")
			return
		}
		rootStruct := rootValue.GetStruct()
		if applicationValue := rootStruct["application"]; applicationValue == nil || !applicationValue.IsString() || applicationValue.GetString() != "NETWORK_CONTROL" {
			m.log.Warn().
				Str("source", source).
				Interface("rootStruct", rootStruct).
				Msg("Ignoring rootStruct should contain a application tag of type string with value NETWORK_CONTROL")
			return
		}
		var blockStart int
		if blockStartValue := rootStruct["blockStart"]; blockStartValue == nil || !blockStartValue.IsByte() {
			m.log.Warn().
				Str("source", source).
				Interface("rootStruct", rootStruct).
				Msg("Ignoring rootStruct should contain a blockStart tag of type byte")
			return
		} else {
			blockStart = int(blockStartValue.GetByte())
		}
		switch blockStart {
		case 0, 88, 176:
		default:
			m.log.Warn().
				Str("source", source).
				Int("blockStart", blockStart).
				Msg("Ignoring unexpected blockStart")
			return
		}

		plcListValue := rootStruct["values"]
		if plcListValue == nil || !plcListValue.IsList() {
			m.log.Warn().
				Str("source", source).
				Interface("rootStruct", rootStruct).
				Msg("Ignoring rootStruct should contain a values tag of type list")
			return
		}
		var foundUnits []byte
		for offset, plcValue := range plcListValue.GetList() {
			unitByteAddress := blockStart + offset
			if unitByteAddress > 0xFF {
				m.log.Warn().
					Str("source", source).
					Int("unitByteAddress", unitByteAddress).
					Msg("Ignoring unitByteAddress out of range")
				break
			}
			if plcValue == nil || !plcValue.IsString() {
				m.log.Warn().
					Str("source", source).
					Stringer("plcValue", plcValue).
					Int("unitByteAddress", unitByteAddress).
					Msg("Ignoring plcValue at unitByteAddress should be a string")
				return
			}
			switch plcValue.GetString() {
			case readWriteModel.GAVState_ON.PLC4XEnumName(), readWriteModel.GAVState_OFF.PLC4XEnumName():
				m.log.Debug().
					Int("unitByteAddress", unitByteAddress).
					Msg("unit does exists")
				foundUnits = append(foundUnits, byte(unitByteAddress))
			case readWriteModel.GAVState_DOES_NOT_EXIST.PLC4XEnumName():
				m.log.Debug().
					Int("unitByteAddress", unitByteAddress).
					Msg("unit does not exists")
			case readWriteModel.GAVState_ERROR.PLC4XEnumName():
				m.log.Warn().
					Int("unitByteAddress", unitByteAddress).
					Msg("unit is in error state")
			}
		}

		resultMutex.Lock()
		for _, unitByteAddress := range foundUnits {
			result[unitByteAddress] = true
		}
		switch blockStart {
		case 0:
			blockOffset0Received = true
		case 88:
			blockOffset88Received = true
		case 176:
			blockOffset176Received = true
		}
		if !allBlocksDone && blockOffset0Received && blockOffset88Received && blockOffset176Received {
			allBlocksDone = true
			close(allBlocksReceived)
		}
		resultMutex.Unlock()
		m.log.Trace().Str("source", source).Int("blockStart", blockStart).Msg("MMI block recorded")
	}

	plcConsumerRegistration := subscriptionHandle.Register(func(event apiModel.PlcSubscriptionEvent) {
		m.log.Trace().Interface("event", event).Msg("handling event")
		if responseCode := event.GetResponseCode("installationMMIMonitor"); responseCode != apiModel.PlcResponseCode_OK {
			m.log.Warn().Interface("event", event).Msg("Ignoring")
			return
		}
		recordBlock(event.GetValue("installationMMIMonitor"), "subscription")
	})
	defer plcConsumerRegistration.Unregister()

	readRequest, err := m.connection.ReadRequestBuilder().
		AddTagAddress("installationMMI", "status/binary/0xFF").
		Build()
	if err != nil {
		return nil, errors.Wrap(err, "Error building the installation MMI")
	}
	readWg := new(sync.WaitGroup)
	defer readWg.Wait()
	readCtx, readCtxCancel := utils.WithNamedTimeout(ctx, "MMI read timeout", 2*time.Second)
	defer readCtxCancel()
	readWg.Go(func() {
		defer func() {
			if err := recover(); err != nil {
				m.log.Error().
					Str("stack", string(debug.Stack())).
					Interface("err", err).
					Msg("panic-ed")
			}
		}()
		defer readCtxCancel()
		m.log.Debug().Interface("readRequest", readRequest).Msg("sending read request")
		readRequestResult := <-readRequest.Execute(readCtx)
		if readRequestResult == nil {
			m.log.Warn().Msg("Empty result reading the mmi")
			return
		}
		if err := readRequestResult.GetErr(); err != nil {
			m.log.Warn().Err(err).Msg("Error reading the mmi")
			return
		}
		response := readRequestResult.GetResponse()
		if response == nil {
			m.log.Warn().Msg("Empty response for installation mmi")
			return
		}
		if responseCode := response.GetResponseCode("installationMMI"); responseCode == apiModel.PlcResponseCode_OK {
			recordBlock(response.GetValue("installationMMI"), "read")
		} else {
			m.log.Warn().
				Stringer("responseCode", responseCode).
				Msg("We got responseCode as response code for installation mmi so we rely on getting it via subscription")
		}
	})

	waitCtx, waitCtxCancel := utils.WithNamedTimeout(ctx, "MMI blocks wait timeout", 2*time.Second)
	defer waitCtxCancel()
	select {
	case <-allBlocksReceived:
	case <-waitCtx.Done():
		err = waitCtx.Err()
		m.log.Trace().Err(err).Msg("Ending prematurely")
		return nil, errors.Wrap(err, "error waiting for other offsets")
	}

	resultMutex.Lock()
	installedUnits := maps.Clone(result)
	resultMutex.Unlock()
	return installedUnits, nil
}

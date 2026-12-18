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
	"cmp"
	"context"
	"encoding/hex"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/rs/zerolog"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	"github.com/apache/plc4x/plc4go/pkg/api/values"
	driverModel "github.com/apache/plc4x/plc4go/protocols/knxnetip/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi"
	_default "github.com/apache/plc4x/plc4go/spi/default"
	"github.com/apache/plc4x/plc4go/spi/errors"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/utils"
	spiValues "github.com/apache/plc4x/plc4go/spi/values"
)

type Browser struct {
	_default.DefaultBrowser
	connection      *Connection
	messageCodec    spi.MessageCodec
	sequenceCounter uint8

	passLogToModel bool
	log            zerolog.Logger
}

func NewBrowser(connection *Connection, messageCodec spi.MessageCodec, _options ...options.WithOption) *Browser {
	passLoggerToModel, _ := options.ExtractPassLoggerToModel(_options...)
	extractCustomLogger := options.ExtractCustomLoggerOrDefaultToGlobal(_options...)
	browser := Browser{
		connection:      connection,
		messageCodec:    messageCodec,
		sequenceCounter: 0,
		passLogToModel:  passLoggerToModel,
		log:             extractCustomLogger,
	}
	browser.DefaultBrowser = _default.NewDefaultBrowser(browser, _options...)
	return &browser
}

func (m Browser) BrowseQuery(ctx context.Context, interceptor func(result apiModel.PlcBrowseItem) bool, _ string, query apiModel.PlcQuery) (apiModel.PlcResponseCode, []apiModel.PlcBrowseItem) {
	opCtx, done, ok := m.connection.enterOperation(ctx)
	if !ok {
		return apiModel.PlcResponseCode_INTERNAL_ERROR, nil
	}
	defer done()

	switch query.(type) {
	case DeviceQuery:
		queryResults, err := m.executeDeviceQuery(opCtx, query.(DeviceQuery), interceptor)
		if err != nil {
			m.log.Warn().Err(err).Msg("Error executing device query")
			return apiModel.PlcResponseCode_INTERNAL_ERROR, nil
		} else {
			return apiModel.PlcResponseCode_OK, queryResults
		}
	case CommunicationObjectQuery:
		queryResults, err := m.executeCommunicationObjectQuery(opCtx, query.(CommunicationObjectQuery), interceptor)
		if err != nil {
			m.log.Warn().Err(err).Msg("Error executing communication object query")
			return apiModel.PlcResponseCode_INTERNAL_ERROR, nil
		} else {
			return apiModel.PlcResponseCode_OK, queryResults
		}
	default:
		return apiModel.PlcResponseCode_INTERNAL_ERROR, nil
	}
}

func (m Browser) executeDeviceQuery(ctx context.Context, query DeviceQuery, interceptor func(result apiModel.PlcBrowseItem) bool) ([]apiModel.PlcBrowseItem, error) {
	// Create a list of address strings, which doesn't contain any ranges, lists or wildcards
	knxAddresses, err := m.calculateAddresses(query)
	if err != nil {
		return nil, err
	}
	if len(knxAddresses) == 0 {
		return nil, errors.New("query resulted in not a single valid address")
	}

	var queryResults []apiModel.PlcBrowseItem
	// Parse each of these expanded addresses and handle them accordingly.
	for _, knxAddress := range knxAddresses {
		// A cancelled browse starts no further device connects.
		if ctx.Err() != nil {
			break
		}
		if queryResult, add := m.browseDevice(ctx, knxAddress, interceptor); add {
			queryResults = append(queryResults, queryResult)
		}
		// Just to slow things down a bit (This way we can't exceed the max number of requests per minute)
		//time.Sleep(time.Millisecond * 20)
	}
	if m.connection.isClosing() {
		return nil, errors.New("connection is closed")
	}
	return queryResults, nil
}

// browseDevice connects to the device at the given address and, if it answers, hands its browse
// item to the interceptor and disconnects again. It reports whether the item goes into the result.
//
// It returns only after the device work it started ended, also when ctx is done: the device connect
// gives up soon then, and a device it connected to is still disconnected, bounded by the request
// timeout. So a caller that cancels a browse and waits for its result knows that no connect or
// disconnect of the browse is under way any more and that it left no device connected.
func (m Browser) browseDevice(ctx context.Context, knxAddress driverModel.KnxAddress, interceptor func(result apiModel.PlcBrowseItem) bool) (apiModel.PlcBrowseItem, bool) {
	// Acquire a browser lease before connecting so concurrent or nested queries share this device
	// connection and only the last holder disconnects it (also on cancel or interceptor panic).
	if err := m.connection.acquireDeviceLease(ctx, knxAddress); err != nil {
		return nil, false
	}
	defer m.releaseDevice(ctx, knxAddress)

	// DeviceConnect always delivers a result: wait for it also when ctx is done.
	deviceConnection := <-m.connection.DeviceConnect(ctx, knxAddress)
	// If the request returned a connection, process it,
	// otherwise just ignore it (the remote was just not responding).
	if deviceConnection.connection == nil {
		return nil, false
	}

	deviceQuery := NewDeviceQuery(
		strconv.Itoa(int(knxAddress.GetMainGroup())),
		strconv.Itoa(int(knxAddress.GetMiddleGroup())),
		strconv.Itoa(int(knxAddress.GetSubGroup())),
	)
	queryResult := spiModel.NewDefaultPlcBrowseItem(
		deviceQuery,
		// Java uses the address as name if the ETS project doesn't provide a better one
		// (KnxNetIpConnection#createBrowseItem).
		deviceQuery.GetAddressString(),
		deviceQuery.GetValueType().String(),
		false,
		false,
		false,
		nil,
		map[string]values.PlcValue{
			"deviceDescriptor": spiValues.NewPlcUINT(deviceConnection.connection.deviceDescriptor),
			"maxApdu":          spiValues.NewPlcUINT(deviceConnection.connection.getMaxApdu()),
		},
	)

	// Pass it to the callback; if the interceptor opted for adding it to the result, do so
	add := true
	if interceptor != nil {
		add = interceptor(queryResult)
	}
	return queryResult, add
}

// releaseDevice drops a browser lease on knxAddress and disconnects from the device once the
// last browser holder of a browser-opened connection has finished.
func (m Browser) releaseDevice(ctx context.Context, knxAddress driverModel.KnxAddress) {
	disconnect, finish := m.connection.releaseDeviceLease(knxAddress)
	if !disconnect {
		return
	}
	defer finish()
	m.disconnectDevice(ctx, knxAddress)
}

// disconnectDevice ends the transport layer connection to a browsed device. The disconnect is
// sent also when ctx is done, bounded by the request timeout: the codec refuses a request with a
// done context, which would leave the device connected until its own connection timeout.
func (m Browser) disconnectDevice(ctx context.Context, knxAddress driverModel.KnxAddress) {
	disconnectCtx, cancel := m.connection.detachedRequestContext(ctx)
	defer cancel()
	// DeviceDisconnect always delivers a result.
	if result := <-m.connection.DeviceDisconnect(disconnectCtx, knxAddress); result.err != nil {
		m.log.Debug().Err(result.err).Str("knxAddress", KnxAddressToString(knxAddress)).Msg("Error disconnecting from a browsed device")
	}
}

// requireReadValue extracts a single tag value from a read result, guarding against cancellation,
// transport errors, nil responses, non-OK response codes, and nil values.
func requireReadValue(ctx context.Context, readResult apiModel.PlcReadRequestResult, tagName string, what string) (values.PlcValue, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if readResult.GetErr() != nil {
		return nil, errors.Wrapf(readResult.GetErr(), "error reading %s", what)
	}
	response := readResult.GetResponse()
	if response == nil {
		return nil, errors.Errorf("error reading %s: empty response", what)
	}
	if code := response.GetResponseCode(tagName); code != apiModel.PlcResponseCode_OK {
		return nil, errors.Errorf("error reading %s: %s", what, code.GetName())
	}
	value := response.GetValue(tagName)
	if value == nil {
		return nil, errors.Errorf("error reading %s: empty value", what)
	}
	return value, nil
}

type comObjectAssociation struct {
	groupAddress    driverModel.KnxGroupAddress
	comObjectNumber uint16
}

func groupAddressSortKey(groupAddress driverModel.KnxGroupAddress) uint16 {
	switch ga := groupAddress.(type) {
	case driverModel.KnxGroupAddress3Level:
		return uint16(ga.GetMainGroup())<<11 | uint16(ga.GetMiddleGroup())<<8 | uint16(ga.GetSubGroup())
	case driverModel.KnxGroupAddress2Level:
		return uint16(ga.GetMainGroup())<<11 | ga.GetSubGroup()
	case driverModel.KnxGroupAddressFreeLevel:
		return ga.GetSubGroup()
	default:
		return 0
	}
}

func (m Browser) executeCommunicationObjectQuery(ctx context.Context, query CommunicationObjectQuery, interceptor func(result apiModel.PlcBrowseItem) bool) ([]apiModel.PlcBrowseItem, error) {
	var results []apiModel.PlcBrowseItem

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	knxAddress := query.toKnxAddress()
	knxAddressString := KnxAddressToString(knxAddress)

	// Acquire a browser lease on the device so standalone queries disconnect on exit (including
	// on error, cancel, or interceptor panic) while nested or concurrent queries share one
	// connection and only the last holder disconnects it.
	if err := m.connection.acquireDeviceLease(ctx, knxAddress); err != nil {
		return nil, err
	}
	defer m.releaseDevice(ctx, knxAddress)

	// If we have a building Key, try that to login in order to access protected
	if m.connection.buildingKey != nil {
		arr := m.connection.DeviceAuthenticate(ctx, knxAddress, m.connection.buildingKey)
		<-arr
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}

	/////////////////////////////////////////////////////////////////////////////////////////////////////
	// Group Address Table reading
	/////////////////////////////////////////////////////////////////////////////////////////////////////

	// First, request the starting address of the group address table
	readRequestBuilder := m.connection.ReadRequestBuilder()
	readRequestBuilder.AddTagAddress("groupAddressTableAddress", knxAddressString+"#1/7")
	readRequest, err := readRequestBuilder.Build()
	if err != nil {
		return nil, errors.Wrap(err, "error creating read request")
	}
	rrr := readRequest.Execute(ctx)
	readResult := <-rrr
	groupAddressTableAddressVal, err := requireReadValue(ctx, readResult, "groupAddressTableAddress", "the group address table starting address")
	if err != nil {
		return nil, err
	}
	groupAddressTableStartAddress := groupAddressTableAddressVal.GetUint32()
	// The read connected to the device, if it wasn't already, and read its device descriptor.
	deviceConnection, ok := m.connection.getDeviceConnection(knxAddress)
	if !ok {
		return nil, errors.Errorf("not connected to the device at %s", knxAddressString)
	}
	deviceDescriptor := deviceConnection.deviceDescriptor

	// Then read one byte at the given location.
	// This will return the number of entries in the group address table (each 2 bytes)
	readRequestBuilder = m.connection.ReadRequestBuilder()
	// Depending on the type of device, query an USINT (1 byte) or UINT (2 bytes)
	// TODO: Do this correctly depending on the device connection device-descriptor
	if deviceDescriptor == uint16(0x07B0) /* SystemB */ {
		readRequestBuilder.AddTagAddress("numberOfAddressTableEntries",
			fmt.Sprintf("%s#%X:UINT", knxAddressString, groupAddressTableStartAddress))
	} else {
		readRequestBuilder.AddTagAddress("numberOfAddressTableEntries",
			fmt.Sprintf("%s#%X:USINT", knxAddressString, groupAddressTableStartAddress))
	}
	readRequest, err = readRequestBuilder.Build()
	if err != nil {
		return nil, errors.Wrap(err, "error creating read request")
	}
	rrr = readRequest.Execute(ctx)
	readResult = <-rrr
	numGroupAddressesVal, err := requireReadValue(ctx, readResult, "numberOfAddressTableEntries", "the number of group address table entries")
	if err != nil {
		return nil, err
	}
	numGroupAddresses := numGroupAddressesVal.GetUint16()

	if deviceDescriptor == uint16(0x07B0) /* SystemB */ {
		groupAddressTableStartAddress += 2
	} else {
		groupAddressTableStartAddress += 3
		numGroupAddresses--
	}

	// Abort, if there aren't any addresses to read.
	if numGroupAddresses == 0 {
		return results, nil
	}

	// Read the data in the group address table
	readRequest, err = m.connection.ReadRequestBuilder().
		AddTagAddress("groupAddressTable",
			fmt.Sprintf("%s#%X[0..%d]:UINT", knxAddressString, groupAddressTableStartAddress, numGroupAddresses-1)).
		Build()
	if err != nil {
		return nil, errors.Wrap(err, "error creating read request")
	}
	rrr = readRequest.Execute(ctx)
	readResult = <-rrr
	groupAddressTableVal, err := requireReadValue(ctx, readResult, "groupAddressTable", "the group address table content")
	if err != nil {
		return nil, err
	}
	var knxGroupAddresses []driverModel.KnxGroupAddress
	ctxForModel := options.GetLoggerContextForModel(ctx, m.log, options.WithPassLoggerToModel(m.passLogToModel))
	if groupAddressTableVal.IsList() {
		for _, groupAddress := range groupAddressTableVal.GetList() {
			groupAddress := Uint16ToKnxGroupAddress(ctxForModel, groupAddress.GetUint16(), 3)
			knxGroupAddresses = append(knxGroupAddresses, groupAddress)
		}
	} else {
		groupAddress := Uint16ToKnxGroupAddress(ctxForModel, groupAddressTableVal.GetUint16(), 3)
		knxGroupAddresses = append(knxGroupAddresses, groupAddress)
	}

	/////////////////////////////////////////////////////////////////////////////////////////////////////
	// Group Address Association Table reading
	/////////////////////////////////////////////////////////////////////////////////////////////////////

	// Now we read the group address association table address
	readRequestBuilder = m.connection.ReadRequestBuilder()
	readRequestBuilder.AddTagAddress("groupAddressAssociationTableAddress",
		fmt.Sprintf("%s#2/7", knxAddressString))
	readRequest, err = readRequestBuilder.Build()
	if err != nil {
		return nil, errors.Wrap(err, "error creating read request")
	}
	rrr = readRequest.Execute(ctx)
	readResult = <-rrr
	groupAddressAssociationTableAddressVal, err := requireReadValue(ctx, readResult, "groupAddressAssociationTableAddress", "the group address association table address")
	if err != nil {
		return nil, err
	}
	groupAddressAssociationTableAddress := groupAddressAssociationTableAddressVal.GetUint16()

	// Then read one uint16 at the given location.
	// This will return the number of entries in the group address table (each 2 bytes)
	readRequestBuilder = m.connection.ReadRequestBuilder()
	if deviceDescriptor == uint16(0x07B0) /* SystemB */ {
		readRequestBuilder.AddTagAddress("numberOfGroupAddressAssociationTableEntries",
			fmt.Sprintf("%s#%X:UINT", knxAddressString, groupAddressAssociationTableAddress))
	} else {
		readRequestBuilder.AddTagAddress("numberOfGroupAddressAssociationTableEntries",
			fmt.Sprintf("%s#%X:USINT", knxAddressString, groupAddressAssociationTableAddress))
	}
	readRequest, err = readRequestBuilder.Build()
	if err != nil {
		return nil, errors.Wrap(err, "error creating read request")
	}
	rrr = readRequest.Execute(ctx)
	readResult = <-rrr
	numAssocEntriesVal, err := requireReadValue(ctx, readResult, "numberOfGroupAddressAssociationTableEntries", "the number of group address association table entries")
	if err != nil {
		return nil, err
	}
	numberOfGroupAddressAssociationTableEntries := numAssocEntriesVal.GetUint16()
	if numberOfGroupAddressAssociationTableEntries == 0 {
		return results, nil
	}

	// Read the data in the group address table
	readRequestBuilder = m.connection.ReadRequestBuilder()
	// TODO: This request needs to be automatically split up into multiple requests.
	// Reasons for splitting up:
	// - Max APDU Size exceeded
	// - Max 63 bytes readable in one request, due to max of count tag
	if deviceDescriptor == uint16(0x07B0) /* SystemB */ {
		readRequestBuilder.AddTagAddress("groupAddressAssociationTable",
			fmt.Sprintf("%s#%X[0..%d]:UDINT", knxAddressString, groupAddressAssociationTableAddress+2, numberOfGroupAddressAssociationTableEntries-1))
	} else {
		readRequestBuilder.AddTagAddress("groupAddressAssociationTable",
			fmt.Sprintf("%s#%X[0..%d]:UINT", knxAddressString, groupAddressAssociationTableAddress+1, numberOfGroupAddressAssociationTableEntries-1))
	}
	readRequest, err = readRequestBuilder.Build()
	if err != nil {
		return nil, errors.Wrap(err, "error creating read request")
	}
	rrr = readRequest.Execute(ctx)
	readResult = <-rrr
	groupAddressAssociationTableVal, err := requireReadValue(ctx, readResult, "groupAddressAssociationTable", "the group address association table content")
	if err != nil {
		return nil, err
	}
	// Output the group addresses
	groupAddressComObjectNumberMapping := map[driverModel.KnxGroupAddress]uint16{}
	if groupAddressAssociationTableVal.IsList() {
		for _, groupAddressAssociation := range groupAddressAssociationTableVal.GetList() {
			groupAddress, comObjectNumber := m.parseAssociationTable(deviceDescriptor,
				knxGroupAddresses, groupAddressAssociation)
			if groupAddress != nil {
				groupAddressComObjectNumberMapping[groupAddress] = comObjectNumber
			}
		}
	} else {
		groupAddress, comObjectNumber := m.parseAssociationTable(deviceDescriptor,
			knxGroupAddresses, groupAddressAssociationTableVal)
		if groupAddress != nil {
			groupAddressComObjectNumberMapping[groupAddress] = comObjectNumber
		}
	}
	associations := make([]comObjectAssociation, 0, len(groupAddressComObjectNumberMapping))
	for groupAddress, comObjectNumber := range groupAddressComObjectNumberMapping {
		associations = append(associations, comObjectAssociation{
			groupAddress:    groupAddress,
			comObjectNumber: comObjectNumber,
		})
	}
	slices.SortFunc(associations, func(a, b comObjectAssociation) int {
		if c := cmp.Compare(a.comObjectNumber, b.comObjectNumber); c != 0 {
			return c
		}
		return cmp.Compare(groupAddressSortKey(a.groupAddress), groupAddressSortKey(b.groupAddress))
	})

	/////////////////////////////////////////////////////////////////////////////////////////////////////
	// Com Object Table reading (Not supported on all devices)
	// (This part is optional and experimental ...)
	/////////////////////////////////////////////////////////////////////////////////////////////////////

	// In case of System B devices, the com object table is read as a property array
	// In this case we can even read only the com objects we're interested in.
	if deviceDescriptor == uint16(0x07B0) /* SystemB */ {
		readRequestBuilder = m.connection.ReadRequestBuilder()
		// Read data for all unique com objects that are assigned a group address.
		addedComObjects := map[uint16]struct{}{}
		for _, assoc := range associations {
			if _, exists := addedComObjects[assoc.comObjectNumber]; exists {
				continue
			}
			addedComObjects[assoc.comObjectNumber] = struct{}{}
			readRequestBuilder.AddTagAddress(strconv.Itoa(int(assoc.comObjectNumber)),
				fmt.Sprintf("%s#3/23/%d", knxAddressString, assoc.comObjectNumber))
		}
		readRequest, err = readRequestBuilder.Build()
		if err != nil {
			return nil, errors.Wrap(err, "error creating read request")
		}
		rrr = readRequest.Execute(ctx)
		readResult = <-rrr
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if readResult.GetErr() != nil {
			return nil, errors.Wrap(readResult.GetErr(), "error reading com object table")
		}
		if readResult.GetResponse() == nil {
			return nil, errors.New("error reading com object table: empty response")
		}
		for _, assoc := range associations {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			groupAddress, comObjectNumber := assoc.groupAddress, assoc.comObjectNumber
			tagName := strconv.Itoa(int(comObjectNumber))
			comObjectVal, err := requireReadValue(ctx, readResult, tagName, "com object settings")
			if err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				continue
			}
			comObjectSettings := comObjectVal.GetUint16()
			data := []uint8{uint8((comObjectSettings >> 8) & 0xFF), uint8(comObjectSettings & 0xFF)}
			ctxForModel := options.GetLoggerContextForModel(ctx, m.log, options.WithPassLoggerToModel(m.passLogToModel))
			descriptor, err := driverModel.GroupObjectDescriptorRealisationTypeBParse(ctxForModel, data)
			if err != nil {
				m.log.Info().Err(err).Msg("error parsing com object descriptor")
				continue
			}

			// Assemble a PlcBrowseFoundTag
			var tag apiModel.PlcTag
			communicationEnable := descriptor.GetCommunicationEnable()
			readable := communicationEnable && descriptor.GetReadEnable()
			writable := communicationEnable && descriptor.GetWriteEnable()
			subscribable := communicationEnable && descriptor.GetTransmitEnable()
			// Find a matching datatype for the given value-type.
			tagType := m.getTagTypeForValueType(descriptor.GetValueType())
			switch groupAddress := groupAddress.(type) {
			case driverModel.KnxGroupAddress3Level:
				address3Level := groupAddress
				tag = NewGroupAddress3LevelPlcTag(strconv.Itoa(int(address3Level.GetMainGroup())),
					strconv.Itoa(int(address3Level.GetMiddleGroup())), strconv.Itoa(int(address3Level.GetSubGroup())),
					&tagType)
			case driverModel.KnxGroupAddress2Level:
				address2Level := groupAddress
				tag = NewGroupAddress2LevelPlcTag(strconv.Itoa(int(address2Level.GetMainGroup())),
					strconv.Itoa(int(address2Level.GetSubGroup())),
					&tagType)
			case driverModel.KnxGroupAddressFreeLevel:
				address1Level := groupAddress
				tag = NewGroupAddress1LevelPlcTag(strconv.Itoa(int(address1Level.GetSubGroup())),
					&tagType)
			}

			queryResult := spiModel.NewDefaultPlcBrowseItem(
				tag,
				fmt.Sprintf("#%d", comObjectNumber),
				"",
				readable,
				writable,
				subscribable,
				nil,
				nil,
			)
			if interceptor == nil || interceptor(queryResult) {
				results = append(results, queryResult)
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	} else if (deviceDescriptor & 0xFFF0) == uint16(0x0700) /* System7 */ {
		// For System 7 Devices we unfortunately can't access the information of where the memory address for the
		// Com Object Table is programmatically, so we have to look up the address which is extracted from the XML data
		// Provided by the manufacturer. Unfortunately in order to be able to do this, we need to get the application
		// version from the device first.

		readRequestBuilder = m.connection.ReadRequestBuilder()
		readRequestBuilder.AddTagAddress("applicationProgramVersion", knxAddressString+"#3/13")
		readRequestBuilder.AddTagAddress("interfaceProgramVersion", knxAddressString+"#4/13")
		readRequest, err = readRequestBuilder.Build()
		if err != nil {
			return nil, errors.Wrap(err, "error creating read request")
		}

		rrr = readRequest.Execute(ctx)
		readRequestResult := <-rrr
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if readRequestResult.GetErr() != nil {
			return nil, errors.Wrap(readRequestResult.GetErr(), "error reading program version")
		}
		readResponse := readRequestResult.GetResponse()
		if readResponse == nil {
			return nil, errors.New("error reading program version: empty response")
		}
		var programVersionData []byte
		if readResponse.GetResponseCode("applicationProgramVersion") == apiModel.PlcResponseCode_OK &&
			readResponse.GetValue("applicationProgramVersion") != nil {
			programVersionData = utils.PlcValueUint8ListToByteArray(readResponse.GetValue("applicationProgramVersion"))
		} else if readResponse.GetResponseCode("interfaceProgramVersion") == apiModel.PlcResponseCode_OK &&
			readResponse.GetValue("interfaceProgramVersion") != nil {
			programVersionData = utils.PlcValueUint8ListToByteArray(readResponse.GetValue("interfaceProgramVersion"))
		}
		applicationId := hex.EncodeToString(programVersionData)

		// Lookup the com object table address
		comObjectTableAddresses, _ := driverModel.ComObjectTableAddressesByName("DEV" + strings.ToUpper(applicationId))
		if comObjectTableAddresses == 0 {
			return nil, errors.Errorf("error getting com address table address. No table entry for application id: %s", applicationId)
		}

		readRequestBuilder = m.connection.ReadRequestBuilder()
		// Read data for all com objects that are assigned a group address
		groupAddressMap := map[uint16][]driverModel.KnxGroupAddress{}
		for _, assoc := range associations {
			groupAddress, comObjectNumber := assoc.groupAddress, assoc.comObjectNumber
			if groupAddressMap[comObjectNumber] == nil {
				groupAddressMap[comObjectNumber] = []driverModel.KnxGroupAddress{}
				entryAddress := comObjectTableAddresses.ComObjectTableAddress() + 3 + (comObjectNumber * 4)
				readRequestBuilder.AddTagAddress(strconv.Itoa(int(comObjectNumber)),
					fmt.Sprintf("%s#%X[0..3]:USINT", knxAddressString, entryAddress))
			}
			groupAddressMap[comObjectNumber] = append(groupAddressMap[comObjectNumber], groupAddress)
		}
		readRequest, err = readRequestBuilder.Build()
		if err != nil {
			return nil, errors.Wrap(err, "error creating read request")
		}
		rrr = readRequest.Execute(ctx)
		readResult = <-rrr
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if readResult.GetErr() != nil {
			return nil, errors.Wrap(readResult.GetErr(), "error reading com object table")
		}
		if readResult.GetResponse() == nil {
			return nil, errors.New("error reading com object table: empty response")
		}

		for _, tagName := range readResult.GetResponse().GetTagNames() {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			val, err := requireReadValue(ctx, readResult, tagName, "com object entry")
			if err != nil {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				continue
			}
			array := utils.PlcValueUint8ListToByteArray(val)
			ctxForModel := options.GetLoggerContextForModel(ctx, m.log, options.WithPassLoggerToModel(m.passLogToModel))
			descriptor, err := driverModel.GroupObjectDescriptorRealisationType7Parse(ctxForModel, array)
			if err != nil {
				return nil, errors.Wrap(err, "error creating read request")
			}

			// We saved the com object number in the tag name.
			comObjectNumber, _ := strconv.ParseUint(tagName, 10, 16)
			groupAddresses := groupAddressMap[uint16(comObjectNumber)]
			communicationEnable := descriptor.GetCommunicationEnable()
			readable := communicationEnable && descriptor.GetReadEnable()
			writable := communicationEnable && descriptor.GetWriteEnable()
			subscribable := communicationEnable && descriptor.GetTransmitEnable()
			// Find a matching datatype for the given value-type.
			tagType := m.getTagTypeForValueType(descriptor.GetValueType())

			// Create a tag for each of the given inputs.
			for _, groupAddress := range groupAddresses {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				tag := m.getTagForGroupAddress(groupAddress, tagType)

				queryResult := spiModel.NewDefaultPlcBrowseItem(
					tag,
					fmt.Sprintf("#%d", comObjectNumber),
					"",
					readable,
					writable,
					subscribable,
					nil,
					nil,
				)
				if interceptor == nil || interceptor(queryResult) {
					results = append(results, queryResult)
				}
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	} else {
		readRequestBuilder = m.connection.ReadRequestBuilder()
		readRequestBuilder.AddTagAddress("comObjectTableAddress", fmt.Sprintf("%s#3/7", knxAddressString))
		readRequest, err = readRequestBuilder.Build()
		if err != nil {
			return nil, errors.Wrap(err, "error creating read request")
		}
		rrr = readRequest.Execute(ctx)
		readResult = <-rrr
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if readResult.GetErr() != nil {
			return nil, errors.Wrap(readResult.GetErr(), "error reading com object table address")
		}
		if readResult.GetResponse() != nil && readResult.GetResponse().GetResponseCode("comObjectTableAddress") == apiModel.PlcResponseCode_OK {
			comObjectTableAddress := readResult.GetResponse().GetValue("comObjectTableAddress")
			m.log.Info().Interface("comObjectTableAddress", comObjectTableAddress).Msg("Com Object Table Address")
		}
	}

	return results, nil
}

func (m Browser) calculateAddresses(query DeviceQuery) ([]driverModel.KnxAddress, error) {
	var explodedAddresses []driverModel.KnxAddress
	mainGroupOptions, err := m.explodeSegment(query.MainGroup, 1, 15)
	if err != nil {
		return nil, err
	}
	middleGroupOptions, err := m.explodeSegment(query.MiddleGroup, 1, 15)
	if err != nil {
		return nil, err
	}
	subGroupOptions, err := m.explodeSegment(query.SubGroup, 0, 255)
	if err != nil {
		return nil, err
	}
	for _, mainOption := range mainGroupOptions {
		for _, middleOption := range middleGroupOptions {
			for _, subOption := range subGroupOptions {
				// Don't try connecting to ourselves.
				if m.connection.ClientKnxAddress != nil {
					currentAddress := driverModel.NewKnxAddress(
						mainOption,
						middleOption,
						subOption,
					)
					explodedAddresses = append(explodedAddresses, currentAddress)
				}
			}
		}
	}
	return explodedAddresses, nil
}

func (m Browser) explodeSegment(segment string, min uint8, max uint8) ([]uint8, error) {
	var segmentOptions []uint8
	if strings.Contains(segment, "*") {
		for i := min; i <= max; i++ {
			segmentOptions = append(segmentOptions, i)
		}
	} else if strings.HasPrefix(segment, "[") && strings.HasSuffix(segment, "]") {
		segment = strings.TrimPrefix(segment, "[")
		segment = strings.TrimSuffix(segment, "]")
		for segment := range strings.SplitSeq(segment, ",") {
			if strings.Contains(segment, "-") {
				split := strings.Split(segment, "-")
				localMin, err := strconv.ParseUint(split[0], 10, 8)
				if err != nil {
					return nil, err
				}
				localMax, err := strconv.ParseUint(split[1], 10, 8)
				if err != nil {
					return nil, err
				}
				for i := localMin; i <= localMax; i++ {
					segmentOptions = append(segmentOptions, uint8(i))
				}
			} else {
				option, err := strconv.ParseUint(segment, 10, 8)
				if err != nil {
					return nil, err
				}
				segmentOptions = append(segmentOptions, uint8(option))
			}
		}
	} else {
		value, err := strconv.ParseUint(segment, 10, 8)
		if err != nil {
			return nil, err
		}
		if uint8(value) >= min && uint8(value) <= max {
			segmentOptions = append(segmentOptions, uint8(value))
		}
	}
	return segmentOptions, nil
}

func (m Browser) parseAssociationTable(deviceDescriptor uint16, knxGroupAddresses []driverModel.KnxGroupAddress, value values.PlcValue) (driverModel.KnxGroupAddress, uint16) {
	var addressIndex uint16
	var comObjectNumber uint16
	if deviceDescriptor == uint16(0x07B0) /* SystemB */ {
		addressIndex = uint16((value.GetUint32()>>16)&0xFFFF) - 1
		comObjectNumber = uint16(value.GetUint32() & 0xFFFF)
	} else {
		addressIndex = ((value.GetUint16() >> 8) & 0xFF) - 1
		comObjectNumber = value.GetUint16() & 0xFF
	}
	if addressIndex < uint16(len(knxGroupAddresses)) {
		groupAddress := knxGroupAddresses[addressIndex]
		return groupAddress, comObjectNumber
	}
	return nil, 0
}

func (m Browser) getTagForGroupAddress(groupAddress driverModel.KnxGroupAddress, datatype driverModel.KnxDatapointType) apiModel.PlcTag {
	switch groupAddress := groupAddress.(type) {
	case driverModel.KnxGroupAddress3Level:
		groupAddress3Level := groupAddress
		return GroupAddress3LevelPlcTag{
			MainGroup:   strconv.Itoa(int(groupAddress3Level.GetMainGroup())),
			MiddleGroup: strconv.Itoa(int(groupAddress3Level.GetMiddleGroup())),
			SubGroup:    strconv.Itoa(int(groupAddress3Level.GetSubGroup())),
			TagType:     &datatype,
		}
	case driverModel.KnxGroupAddress2Level:
		groupAddress2Level := groupAddress
		return GroupAddress2LevelPlcTag{
			MainGroup: strconv.Itoa(int(groupAddress2Level.GetMainGroup())),
			SubGroup:  strconv.Itoa(int(groupAddress2Level.GetSubGroup())),
			TagType:   &datatype,
		}
	case driverModel.KnxGroupAddressFreeLevel:
		groupAddress1Level := groupAddress
		return GroupAddress1LevelPlcTag{
			MainGroup: strconv.Itoa(int(groupAddress1Level.GetSubGroup())),
			TagType:   &datatype,
		}
	}
	return nil
}

func (m Browser) getTagTypeForValueType(valueType driverModel.ComObjectValueType) driverModel.KnxDatapointType {
	switch valueType {
	case driverModel.ComObjectValueType_BIT1:
		return driverModel.KnxDatapointType_BOOL
	case driverModel.ComObjectValueType_BIT2:
		// Will be an array
		return driverModel.KnxDatapointType_BOOL
	case driverModel.ComObjectValueType_BIT3:
		// Will be an array
		return driverModel.KnxDatapointType_BOOL
	case driverModel.ComObjectValueType_BIT4:
		// Will be an array
		return driverModel.KnxDatapointType_BOOL
	case driverModel.ComObjectValueType_BIT5:
		// Will be an array
		return driverModel.KnxDatapointType_BOOL
	case driverModel.ComObjectValueType_BIT6:
		// Will be an array
		return driverModel.KnxDatapointType_BOOL
	case driverModel.ComObjectValueType_BIT7:
		// Will be an array
		return driverModel.KnxDatapointType_BOOL
	case driverModel.ComObjectValueType_BYTE1:
		return driverModel.KnxDatapointType_USINT
	case driverModel.ComObjectValueType_BYTE2:
		return driverModel.KnxDatapointType_UINT
	case driverModel.ComObjectValueType_BYTE3:
		return driverModel.KnxDatapointType_UDINT
	case driverModel.ComObjectValueType_BYTE4:
		return driverModel.KnxDatapointType_UDINT
	case driverModel.ComObjectValueType_BYTE6:
		// Will be an array
		return driverModel.KnxDatapointType_USINT
	case driverModel.ComObjectValueType_BYTE8:
		// Will be an array
		return driverModel.KnxDatapointType_USINT
	case driverModel.ComObjectValueType_BYTE10:
		// Will be an array
		return driverModel.KnxDatapointType_USINT
	case driverModel.ComObjectValueType_BYTE14:
		// Will be an array
		return driverModel.KnxDatapointType_USINT
	}
	// Just return "byte" in any other case.
	return driverModel.KnxDatapointType_USINT
}

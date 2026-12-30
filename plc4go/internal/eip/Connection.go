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

package eip

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/rs/zerolog"

	plc4go "github.com/apache/plc4x/plc4go/pkg/api"
	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/eip/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi"
	_default "github.com/apache/plc4x/plc4go/spi/default"
	"github.com/apache/plc4x/plc4go/spi/errors"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/tracer"
	"github.com/apache/plc4x/plc4go/spi/transactions"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

const (
	DefaultSenderContext = "PLC4X   "
	EmptySessionHandle   = uint32(0)
	EmptyInterfaceHandle = uint32(0)
)

type Connection struct {
	_default.DefaultConnection

	messageCodec              spi.MessageCodec
	configuration             Configuration
	driverContext             DriverContext
	tm                        transactions.RequestTransactionManager
	sessionState              *SessionState
	cipEncapsulationAvailable bool
	tracer                    tracer.Tracer

	wg sync.WaitGroup // use to track spawned go routines

	// setupDone is closed when the setup Connect left running in the background ends, with its
	// error in setupErr; nil when Connect ran the setup itself.
	setupDone chan struct{}
	setupErr  error

	log      zerolog.Logger
	_options []options.WithOption // Used to pass them downstream
}

var (
	_ spi.TransportInstanceExposer = (*Connection)(nil)
)

func NewConnection(
	messageCodec spi.MessageCodec,
	configuration Configuration,
	driverContext DriverContext,
	tagHandler spi.PlcTagHandler,
	tm transactions.RequestTransactionManager,
	connectionOptions map[string][]string,
	_options ...options.WithOption,
) *Connection {
	customLogger := options.ExtractCustomLoggerOrDefaultToGlobal(_options...)
	connection := &Connection{
		messageCodec:  messageCodec,
		configuration: configuration,
		driverContext: driverContext,
		tm:            tm,
		sessionState:  NewSessionState(customLogger, configuration),
		log:           customLogger,
		_options:      _options,
	}
	if traceEnabledOption, ok := connectionOptions["traceEnabled"]; ok {
		if len(traceEnabledOption) == 1 {
			// TODO: Fix this.
			//			connection.tracer = spi.NewTracer(connection.connectionId)
		}
	}
	connection.DefaultConnection = _default.NewDefaultConnection(connection,
		append(_options,
			_default.WithPlcTagHandler(tagHandler),
			_default.WithPlcValueHandler(NewValueHandler(_options...)),
		)...,
	)

	return connection
}

func (c *Connection) GetConnectionId() string {
	// TODO: Fix this
	return "" //c.connectionId
}

func (c *Connection) IsTraceEnabled() bool {
	return c.tracer != nil
}

func (c *Connection) GetTracer() tracer.Tracer {
	return c.tracer
}

func (c *Connection) GetConnection() plc4go.PlcConnection {
	return c
}

func (c *Connection) GetMessageCodec() spi.MessageCodec {
	return c.messageCodec
}

func (c *Connection) Connect(ctx context.Context) error {
	c.log.Trace().Msg("Connecting")
	if err := c.messageCodec.Connect(ctx); err != nil {
		return errors.Wrap(err, "error connecting message codec")
	}

	// For testing purposes we can skip the waiting for a complete connection
	if !c.driverContext.awaitSetupComplete {
		// The caller's ctx is canceled as soon as GetConnection returns - the
		// background handshake must not inherit that cancellation (GH-954).
		setupCtx := context.WithoutCancel(ctx)
		setupDone := make(chan struct{})
		c.setupDone = setupDone
		c.wg.Go(func() {
			defer close(setupDone)
			setupCtx, cancel := utils.WithNamedTimeout(setupCtx, "eip setup timeout", 10*time.Second)
			defer cancel()
			if err := c.setupConnection(setupCtx); err != nil {
				c.setupErr = err
				c.log.Error().Err(err).Msg("error during setup connection")
			}
		})
		c.log.Warn().Msg("Connection used in an unsafe way. !!!DON'T USE IN PRODUCTION!!!")
		// Here we write directly and don't wait till the connection is "really" connected
		c.SetConnected(true)
		return nil
	}

	// plc4j gives its connect handshake five request timeouts, and each of its requests one; a
	// caller who brought a deadline of their own keeps it for the handshake as a whole.
	setupCtx, cancelSetup := withRequestTimeout(ctx, 5*c.configuration.requestTimeout)
	defer cancelSetup()
	if err := c.setupConnection(setupCtx); err != nil {
		if disconnectErr := c.messageCodec.Disconnect(); disconnectErr != nil {
			c.log.Debug().Err(disconnectErr).Msg("error disconnecting after failed setup")
		}
		return errors.Wrap(err, "error during setup connection")
	}
	return nil
}

// AwaitSetupComplete waits for the setup Connect left running in the background, when the driver
// was told not to await it (driver testsuite), and returns its error. It returns at once when
// Connect ran the setup itself.
func (c *Connection) AwaitSetupComplete(ctx context.Context) error {
	if c.setupDone == nil {
		return nil
	}
	select {
	case <-c.setupDone:
		return c.setupErr
	case <-ctx.Done():
		return errors.Wrap(context.Cause(ctx), "waiting for the connection setup")
	}
}

func (c *Connection) Close() error {
	ctx := context.TODO()
	ctx, cancelFunc := utils.WithNamedTimeout(ctx, "connection close timeout", 5*time.Second)
	defer cancelFunc()
	if c.sessionState.connectionId != 0 {
		c.log.Debug().Msg("Sending ForwardClose request")
		forwardClose := readWriteModel.NewCipRRData(
			c.sessionState.sessionHandle, uint32(readWriteModel.CIPStatus_Success), c.sessionState.senderContext, 0,
			EmptyInterfaceHandle, 0,
			[]readWriteModel.TypeId{
				readWriteModel.NewNullAddressItem(),
				readWriteModel.NewUnConnectedDataItem(readWriteModel.NewCipConnectionManagerCloseRequest(
					2,
					readWriteModel.NewLogicalSegment(readWriteModel.NewClassID(0, 6)),
					readWriteModel.NewLogicalSegment(readWriteModel.NewInstanceID(0, 1)),
					0, 10, 14,
					c.sessionState.connectionSerialNumber, 4919, 42,
					c.sessionState.connectionPathSize, c.sessionState.routingAddress,
				)),
			},
		)
		// Many devices close the socket right after this - errors are expected and ignored.
		if err := c.messageCodec.Send(ctx, "forward_close", forwardClose); err != nil {
			c.log.Debug().Err(err).Msg("error sending forward close")
		}
		c.sessionState.connectionId = 0
	}
	c.log.Debug().Msg("Sending UnregisterSession EIP Packet")
	if err := c.messageCodec.Send(ctx, "unregister_session",
		readWriteModel.NewEipDisconnectRequest(c.sessionState.sessionHandle, 0, []byte(DefaultSenderContext), 0),
	); err != nil {
		c.log.Debug().Err(err).Msg("error sending unregister session request")
	}
	// Unregister gets no response
	time.Sleep(100 * time.Millisecond) // Just to make sure it gets out
	if err := c.messageCodec.Disconnect(); err != nil {
		c.log.Warn().Err(err).Msg("error disconnecting message codec")
	}
	c.log.Debug().
		Uint32("sessionHandle", c.sessionState.sessionHandle).
		Msg("Unregistered session")

	// Wait for background goroutines (e.g. the async setup handshake spawned in
	// Connect) to finish now that the codec is disconnected - pending setup
	// requests will fail fast against the disconnected codec. Bound the wait so
	// a stuck goroutine can't hang Close() forever.
	waitDone := make(chan struct{})
	go func() {
		c.wg.Wait()
		close(waitDone)
	}()
	select {
	case <-waitDone:
	case <-time.After(15 * time.Second):
		c.log.Warn().Msg("timed out waiting for background goroutines to finish during close")
	}
	return nil
}

func (c *Connection) setupConnection(ctx context.Context) error {
	if err := c.listServices(ctx); err != nil {
		return errors.Wrap(err, "error listing services")
	}
	if err := c.registerSession(ctx); err != nil {
		return errors.Wrap(err, "error registering session")
	}
	if c.configuration.forceUnconnectedOperation {
		c.log.Debug().Msg("Unconnected operation forced, skipping the capability probe")
		c.SetConnected(true)
		return nil
	}
	if err := c.probeClassObjectSupport(ctx); err != nil {
		// A probe failure (timeout, error status, malformed reply) is not fatal: keep whatever
		// the probe managed to establish and fall through to unconnected operation for the
		// rest, like plc4j does, instead of failing the connect.
		c.log.Debug().Err(err).Msg("Capability probe failed, keeping the state achieved")
	}
	if c.sessionState.useConnectionManager {
		if err := c.openConnectionManager(ctx); err != nil {
			// Deliberate deviation from plc4j (which fails the connect here): a device
			// that advertises a connection manager but rejects the ForwardOpen is still
			// usable through unconnected messaging.
			c.log.Debug().Err(err).Msg("ForwardOpen failed, falling back to unconnected mode")
			c.sessionState.useConnectionManager = false
		}
	}
	c.SetConnected(true)
	return nil
}

func (c *Connection) listServices(ctx context.Context) error {
	c.log.Debug().Msg("Sending ListServices request")
	message, err := sendRequestAndWait(ctx, c.log, c.messageCodec, c.configuration.requestTimeout, "list_services",
		readWriteModel.NewListServicesRequest(
			EmptySessionHandle, uint32(readWriteModel.CIPStatus_Success), []byte(DefaultSenderContext), 0,
		), func(message spi.Message) bool {
			_, ok := message.(readWriteModel.EipPacket)
			return ok
		})
	if err != nil {
		return err
	}
	listServicesResponse, ok := message.(readWriteModel.ListServicesResponse)
	if !ok {
		// Like plc4j, tolerate a device that replies with something other than a
		// well-formed ListServicesResponse and just proceed to RegisterSession.
		c.log.Debug().Type("responseType", message).Msg("Device did not reply with a ListServicesResponse, proceeding without it")
		return nil
	}
	if len(listServicesResponse.GetTypeIds()) == 0 {
		c.log.Debug().Msg("ListServices response contains no services, proceeding without it")
		return nil
	}
	servicesResponse, ok := listServicesResponse.GetTypeIds()[0].(readWriteModel.ServicesResponse)
	if !ok {
		c.log.Debug().Type("typeId", listServicesResponse.GetTypeIds()[0]).Msg("Unexpected type id in ListServices response, proceeding without it")
		return nil
	}
	if !servicesResponse.GetSupportsCIPEncapsulation() {
		return errors.New("device does not support CIP encapsulation")
	}
	c.cipEncapsulationAvailable = true
	c.log.Debug().Msg("Device supports CIP over EIP encapsulation")
	return nil
}

func (c *Connection) registerSession(ctx context.Context) error {
	c.log.Debug().Msg("Sending RegisterSession request")
	message, err := sendRequestAndWait(ctx, c.log, c.messageCodec, c.configuration.requestTimeout, "register_session",
		readWriteModel.NewEipConnectionRequest(
			EmptySessionHandle, uint32(readWriteModel.CIPStatus_Success), []byte(DefaultSenderContext), 0,
		), func(message spi.Message) bool {
			_, ok := message.(readWriteModel.EipPacket)
			return ok
		})
	if err != nil {
		return err
	}
	connectionResponse, ok := message.(readWriteModel.EipConnectionResponse)
	if !ok {
		// Some devices skip ahead to the connection manager - proceed without a
		// registered session, like plc4j.
		c.log.Debug().Type("responseType", message).Msg("Device skipped session registration")
		return nil
	}
	if connectionResponse.GetStatus() != uint32(readWriteModel.CIPStatus_Success) {
		return errors.Errorf("got status code while registering session [%d]", connectionResponse.GetStatus())
	}
	c.sessionState.sessionHandle = connectionResponse.GetSessionHandle()
	c.sessionState.senderContext = connectionResponse.GetSenderContext()
	c.log.Debug().Uint32("sessionHandle", c.sessionState.sessionHandle).Msg("Got assigned with session handle")
	return nil
}

// probeClassObjectSupport works out which CIP classes the device implements.
//
// Get_Attribute_All on the message router used to serve as the probe, but its attribute list does
// not actually enumerate the supported classes, so every class of interest is asked about directly
// with Get_Attribute_Single. Mirrors EipTcpConnection.probeClassObjectSupport in plc4j.
func (c *Connection) probeClassObjectSupport(ctx context.Context) error {
	hasConnectionManager, err := c.checkClassObjectSupport(ctx, readWriteModel.CIPClassID_ConnectionManager)
	if err != nil {
		return err
	}
	c.sessionState.useConnectionManager = hasConnectionManager
	hasMessageRouter, err := c.checkClassObjectSupport(ctx, readWriteModel.CIPClassID_MessageRouter)
	if err != nil {
		return err
	}
	c.sessionState.useMessageRouter = hasMessageRouter
	c.log.Debug().
		Bool("useMessageRouter", c.sessionState.useMessageRouter).
		Bool("useConnectionManager", c.sessionState.useConnectionManager).
		Msg("Probed device capabilities")
	// Keeps the Get_Attribute_All path in use; the reply is only logged.
	return c.checkClassObjectAttributes(ctx, readWriteModel.CIPClassID_Identity)
}

// checkClassObjectSupport asks a single CIP class for attribute 1 (Revision) at instance 0, which
// is the class level. Every CIP class has to answer that, so a success status means the device
// implements the class and an error status means it does not.
func (c *Connection) checkClassObjectSupport(ctx context.Context, classId readWriteModel.CIPClassID) (bool, error) {
	probe := readWriteModel.NewCipRRData(
		c.sessionState.sessionHandle, uint32(readWriteModel.CIPStatus_Success), c.sessionState.senderContext, 0,
		EmptyInterfaceHandle, 0,
		[]readWriteModel.TypeId{
			readWriteModel.NewNullAddressItem(),
			readWriteModel.NewUnConnectedDataItem(readWriteModel.NewGetAttributeSingleRequest(
				readWriteModel.NewLogicalSegment(readWriteModel.NewClassID(0, uint8(classId))),
				readWriteModel.NewLogicalSegment(readWriteModel.NewInstanceID(0, 0)),
				readWriteModel.NewLogicalSegment(readWriteModel.NewAttributeID(0, 1)),
			)),
		},
	)
	service, err := c.exchangeCipService(ctx, "get_attribute_single", probe)
	if err != nil {
		return false, err
	}
	// Every CIP response carries the general status in the header they all share, so the concrete
	// response type does not matter here.
	response, ok := service.(readWriteModel.CipServiceResponse)
	if !ok {
		return false, nil
	}
	hasSupport := response.GetStatus() == uint8(readWriteModel.CIPStatus_Success)
	c.log.Debug().
		Stringer("classId", classId).
		Uint8("status", response.GetStatus()).
		Bool("hasSupport", hasSupport).
		Msg("Probed CIP class")
	return hasSupport, nil
}

// checkClassObjectAttributes reads a class' whole attribute list. Nothing depends on the result,
// it is kept so the Get_Attribute_All path stays covered and can be built on later.
func (c *Connection) checkClassObjectAttributes(ctx context.Context, classId readWriteModel.CIPClassID) error {
	request := readWriteModel.NewCipRRData(
		c.sessionState.sessionHandle, uint32(readWriteModel.CIPStatus_Success), c.sessionState.senderContext, 0,
		EmptyInterfaceHandle, 0,
		[]readWriteModel.TypeId{
			readWriteModel.NewNullAddressItem(),
			readWriteModel.NewUnConnectedDataItem(readWriteModel.NewGetAttributeAllRequest(
				readWriteModel.NewLogicalSegment(readWriteModel.NewClassID(0, uint8(classId))),
				readWriteModel.NewLogicalSegment(readWriteModel.NewInstanceID(0, 1)),
			)),
		},
	)
	service, err := c.exchangeCipService(ctx, "get_attribute_all", request)
	if err != nil {
		return err
	}
	if response, ok := service.(readWriteModel.GetAttributeAllResponse); ok &&
		response.GetStatus() == uint8(readWriteModel.CIPStatus_Success) && response.GetAttributes() != nil {
		c.log.Debug().Interface("numberActive", response.GetAttributes().GetNumberActive()).Msg("Read class attributes")
	}
	return nil
}

// exchangeCipService sends an unconnected CIP request and digs the CIP service out of the reply.
func (c *Connection) exchangeCipService(ctx context.Context, name string, request readWriteModel.EipPacket) (readWriteModel.CipService, error) {
	message, err := sendRequestAndWait(ctx, c.log, c.messageCodec, c.configuration.requestTimeout, name, request,
		func(message spi.Message) bool {
			_, ok := message.(readWriteModel.CipRRData)
			return ok
		})
	if err != nil {
		return nil, err
	}
	cipRRData := message.(readWriteModel.CipRRData)
	if cipRRData.GetStatus() != uint32(readWriteModel.CIPStatus_Success) {
		return nil, errors.Errorf("got status code on %s [%d]", name, cipRRData.GetStatus())
	}
	if len(cipRRData.GetTypeIds()) < 2 {
		return nil, errors.Errorf("%s response contains no data item", name)
	}
	dataItem, ok := cipRRData.GetTypeIds()[1].(readWriteModel.UnConnectedDataItem)
	if !ok {
		return nil, errors.Errorf("unexpected type id in %s response: %T", name, cipRRData.GetTypeIds()[1])
	}
	return dataItem.GetService(), nil
}

func (c *Connection) openConnectionManager(ctx context.Context) error {
	c.log.Debug().Msg("Sending ForwardOpen request")
	forwardOpen := readWriteModel.NewCipRRData(
		c.sessionState.sessionHandle, uint32(readWriteModel.CIPStatus_Success), c.sessionState.senderContext, 0,
		EmptyInterfaceHandle, 0,
		[]readWriteModel.TypeId{
			readWriteModel.NewNullAddressItem(),
			readWriteModel.NewUnConnectedDataItem(readWriteModel.NewCipConnectionManagerRequest(
				readWriteModel.NewLogicalSegment(readWriteModel.NewClassID(0, 6)),
				readWriteModel.NewLogicalSegment(readWriteModel.NewInstanceID(0, 1)),
				0, 10, 14, 536870914, 33944,
				c.sessionState.connectionSerialNumber, 4919, 42, 3, 2101812,
				readWriteModel.NewNetworkConnectionParameters(4002, false, 2, 0, true),
				2113537,
				readWriteModel.NewNetworkConnectionParameters(4002, false, 2, 0, true),
				readWriteModel.NewTransportType(true, 2, 3),
				c.sessionState.connectionPathSize, c.sessionState.routingAddress,
			)),
		},
	)
	message, err := sendRequestAndWait(ctx, c.log, c.messageCodec, c.configuration.requestTimeout, "forward_open", forwardOpen,
		func(message spi.Message) bool {
			_, ok := message.(readWriteModel.CipRRData)
			return ok
		})
	if err != nil {
		return err
	}
	cipRRData := message.(readWriteModel.CipRRData)
	if cipRRData.GetStatus() != uint32(readWriteModel.CIPStatus_Success) {
		return errors.Errorf("got status code while opening connection manager [%d]", cipRRData.GetStatus())
	}
	if len(cipRRData.GetTypeIds()) < 2 {
		return errors.New("ForwardOpen response contains no data item")
	}
	dataItem, ok := cipRRData.GetTypeIds()[1].(readWriteModel.UnConnectedDataItem)
	if !ok {
		return errors.Errorf("unexpected type id in ForwardOpen response: %T", cipRRData.GetTypeIds()[1])
	}
	// A rejected Forward_Open replies in CIP's shorter "unsuccessful" format, which is modelled
	// as its own type, so the reply's type says whether the connection was opened and only the
	// successful one carries a connection id.
	switch connectionManagerResponse := dataItem.GetService().(type) {
	case readWriteModel.CipConnectionManagerResponseSuccess:
		c.sessionState.connectionId = connectionManagerResponse.GetOtConnectionId()
		c.log.Debug().Uint32("connectionId", c.sessionState.connectionId).Msg("Got assigned with connection id")
		return nil
	case readWriteModel.CipConnectionManagerResponseFailure:
		return errors.Errorf("device rejected the ForwardOpen: status %d, extended status %v, remaining connection path %d words",
			connectionManagerResponse.GetStatus(), connectionManagerResponse.GetExtStatus(),
			connectionManagerResponse.GetRemainingPathSize())
	default:
		return errors.Errorf("unexpected service in ForwardOpen response: %T", dataItem.GetService())
	}
}

func (c *Connection) GetMetadata() apiModel.PlcConnectionMetadata {
	return &_default.DefaultConnectionMetadata{
		ProvidesReading: true,
		ProvidesWriting: true,
		// Stated explicitly rather than left to the zero value: the eip driver implements
		// neither subscribing nor browsing, so both builders fall through to
		// _default.DefaultConnection and panic. Flip these the moment that changes.
		ProvidesSubscribing: false,
		ProvidesBrowsing:    false,
	}
}

func (c *Connection) ReadRequestBuilder() apiModel.PlcReadRequestBuilder {
	return spiModel.NewDefaultPlcReadRequestBuilder(
		c.GetPlcTagHandler(),
		NewReader(
			c.messageCodec,
			c.tm,
			c.configuration,
			c.sessionState,
			append(c._options, options.WithCustomLogger(c.log))...,
		),
	)
}

func (c *Connection) WriteRequestBuilder() apiModel.PlcWriteRequestBuilder {
	return spiModel.NewDefaultPlcWriteRequestBuilder(
		c.GetPlcTagHandler(),
		c.GetPlcValueHandler(),
		NewWriter(
			c.messageCodec,
			c.tm,
			c.configuration,
			c.sessionState,
			append(c._options, options.WithCustomLogger(c.log))...,
		),
	)
}

func (c *Connection) String() string {
	return fmt.Sprintf("eip.Connection")
}

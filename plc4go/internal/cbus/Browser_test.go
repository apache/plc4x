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
	"encoding/hex"
	"fmt"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	plc4go "github.com/apache/plc4x/plc4go/pkg/api"
	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	apiValues "github.com/apache/plc4x/plc4go/pkg/api/values"
	readWriteModel "github.com/apache/plc4x/plc4go/protocols/cbus/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi"
	_default "github.com/apache/plc4x/plc4go/spi/default"
	"github.com/apache/plc4x/plc4go/spi/errors"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
	"github.com/apache/plc4x/plc4go/spi/testutils"
	"github.com/apache/plc4x/plc4go/spi/transports"
	"github.com/apache/plc4x/plc4go/spi/transports/test"
	spiValues "github.com/apache/plc4x/plc4go/spi/values"
)

func TestNewBrowser(t *testing.T) {
	assert.NotNil(t, NewBrowser(nil))
}

func TestBrowser_BrowseQuery(t *testing.T) {
	// TODO: FIXME: browse broken
	t.Skip("Apparently the browse result mapping doesn't work anymore")
	type fields struct {
		DefaultBrowser  _default.DefaultBrowser
		connection      plc4go.PlcConnection
		sequenceCounter uint8
	}
	type args struct {
		ctx         context.Context
		interceptor func(result apiModel.PlcBrowseItem) bool
		queryName   string
		query       apiModel.PlcQuery
	}
	tests := []struct {
		name             string
		fields           fields
		args             args
		setup            func(t *testing.T, fields *fields, args *args)
		wantResponseCode apiModel.PlcResponseCode
		wantQueryResults []apiModel.PlcBrowseItem
	}{
		{
			name:             "invalid address",
			wantResponseCode: apiModel.PlcResponseCode_INVALID_ADDRESS,
		},
		{
			name: "non responding browse",
			args: args{
				interceptor: func(result apiModel.PlcBrowseItem) bool {
					// No-OP
					return true
				},
				queryName: "testQuery",
				query:     NewUnitInfoQuery(readWriteModel.NewUnitAddress(2), nil, 1),
			},
			setup: func(t *testing.T, fields *fields, args *args) {
				_options := testutils.EnrichOptionsWithOptionsForTesting(t)

				transport := test.NewTransport(_options...)
				transportUrl := url.URL{Scheme: "test"}
				transportInstance, err := transport.CreateTransportInstance(transportUrl, nil, _options...)
				require.NoError(t, err)
				t.Cleanup(func() {
					t.Log(transportInstance.Close())
				})
				type MockState uint8
				const (
					RESET MockState = iota
					APPLICATION_FILTER_1
					APPLICATION_FILTER_2
					INTERFACE_OPTIONS_3
					INTERFACE_OPTIONS_1_PUN
					INTERFACE_OPTIONS_1
					DONE
				)
				currentState := atomic.Value{}
				currentState.Store(RESET)
				stateChangeMutex := sync.Mutex{}
				transportInstance.(*test.TransportInstance).SetWriteInterceptor(func(transportInstance *test.TransportInstance, data []byte) {
					t.Logf("reacting to\n%s", hex.Dump(data))
					stateChangeMutex.Lock()
					defer stateChangeMutex.Unlock()
					switch currentState.Load().(MockState) {
					case RESET:
						t.Log("Dispatching reset echo")
						transportInstance.FillReadBuffer([]byte("~~~\r"))
						currentState.Store(APPLICATION_FILTER_1)
					case APPLICATION_FILTER_1:
						t.Log("Dispatching app1 echo and confirm")
						transportInstance.FillReadBuffer([]byte("@A32100FF\r"))
						transportInstance.FillReadBuffer([]byte("322100AD\r\n"))
						currentState.Store(APPLICATION_FILTER_2)
					case APPLICATION_FILTER_2:
						t.Log("Dispatching app2 echo and confirm")
						transportInstance.FillReadBuffer([]byte("@A32200FF\r"))
						transportInstance.FillReadBuffer([]byte("322200AC\r\n"))
						currentState.Store(INTERFACE_OPTIONS_3)
					case INTERFACE_OPTIONS_3:
						t.Log("Dispatching interface 3 echo and confirm")
						transportInstance.FillReadBuffer([]byte("@A342000A\r"))
						transportInstance.FillReadBuffer([]byte("3242008C\r\n"))
						currentState.Store(INTERFACE_OPTIONS_1_PUN)
					case INTERFACE_OPTIONS_1_PUN:
						t.Log("Dispatching interface 1 PUN echo and confirm???")
						transportInstance.FillReadBuffer([]byte("@A3410079\r"))
						transportInstance.FillReadBuffer([]byte("3241008D\r\n"))
						currentState.Store(INTERFACE_OPTIONS_1)
					case INTERFACE_OPTIONS_1:
						t.Log("Dispatching interface 1 echo and confirm???")
						transportInstance.FillReadBuffer([]byte("@A3300079\r"))
						transportInstance.FillReadBuffer([]byte("3230009E\r\n"))
						currentState.Store(DONE)
					case DONE:
						t.Log("Connection dance done")

						t.Log("Dispatching 3 MMI segments")
						transportInstance.FillReadBuffer([]byte("86020200F900FF0094120006000000000000000008000000000000000000CA\r\n"))
						transportInstance.FillReadBuffer([]byte("86020200F900FF580000000000000000000000000000000000000000000026\r\n"))
						transportInstance.FillReadBuffer([]byte("86020200F700FFB00000000000000000000000000000000000000000D0\r\n"))

						t.Log("Dispatching manufacturer")
						transportInstance.FillReadBuffer([]byte("g.890050435F434E49454422\r\n"))
					}
				})
				err = transport.AddPreregisteredInstances(transportUrl, transportInstance)
				require.NoError(t, err)
				driver := NewDriver(_options...)
				t.Cleanup(func() {
					t.Log(driver.Close())
				})
				connection, err := driver.GetConnection(t.Context(), transportUrl, map[string]transports.Transport{"test": transport}, map[string][]string{})
				require.NoError(t, err)
				fields.connection = connection
				t.Cleanup(func() {
					t.Log(fields.connection.Close())
				})

				args.ctx = testutils.TestContext(t)
				var cancelFunc context.CancelFunc
				args.ctx, cancelFunc = context.WithTimeout(args.ctx, 20*time.Second)
				t.Cleanup(cancelFunc)
			},
			wantResponseCode: apiModel.PlcResponseCode_OK,
			wantQueryResults: []apiModel.PlcBrowseItem{
				&spiModel.DefaultPlcBrowseItem{
					Tag:      NewCALIdentifyTag(readWriteModel.NewUnitAddress(2), nil, readWriteModel.Attribute_Manufacturer, 1),
					Name:     "testQuery",
					Readable: true,
					Options: map[string]apiValues.PlcValue{
						"CurrentValue": spiValues.NewPlcSTRING("PC_CNIED"),
					},
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.setup != nil {
				tt.setup(t, &tt.fields, &tt.args)
			}
			m := Browser{
				DefaultBrowser:  tt.fields.DefaultBrowser,
				connection:      tt.fields.connection,
				sequenceCounter: tt.fields.sequenceCounter,
				log:             testutils.ProduceTestingLogger(t),
			}
			got, got1 := m.BrowseQuery(tt.args.ctx, tt.args.interceptor, tt.args.queryName, tt.args.query)
			assert.Equalf(t, tt.wantResponseCode, got, "BrowseQuery(%v, func(), %v,\n%v\n)", tt.args.ctx, tt.args.queryName, tt.args.query)
			assert.Equalf(t, tt.wantQueryResults, got1, "BrowseQuery(%v, func(), %v, \n%v\n)", tt.args.ctx, tt.args.queryName, tt.args.query)
			if m.connection != nil && m.connection.IsConnected() {
				t.Log("Closing connection")
				t.Log(m.connection.Close())
			}
		})
	}
}

func TestBrowser_browseUnitInfo(t *testing.T) {
	// TODO: Make this test less flaky.
	t.Skip("This test seems to be continuously randomly failing the build ... ")
	type fields struct {
		DefaultBrowser  _default.DefaultBrowser
		connection      plc4go.PlcConnection
		sequenceCounter uint8
	}
	type args struct {
		ctx         context.Context
		interceptor func(result apiModel.PlcBrowseItem) bool
		queryName   string
		query       *unitInfoQuery
	}
	tests := []struct {
		name             string
		fields           fields
		args             args
		setup            func(t *testing.T, fields *fields, args *args)
		wantResponseCode apiModel.PlcResponseCode
		wantQueryResults []apiModel.PlcBrowseItem
	}{
		{
			name: "non responding browse",
			args: args{
				interceptor: func(result apiModel.PlcBrowseItem) bool {
					// No-OP
					return true
				},
				queryName: "testQuery",
				query:     NewUnitInfoQuery(readWriteModel.NewUnitAddress(2), nil, 1).(*unitInfoQuery),
			},
			setup: func(t *testing.T, fields *fields, args *args) {
				_options := testutils.EnrichOptionsWithOptionsForTesting(t)

				transport := test.NewTransport(_options...)
				transportUrl := url.URL{Scheme: "test"}
				transportInstance, err := transport.CreateTransportInstance(transportUrl, nil, _options...)
				require.NoError(t, err)
				t.Cleanup(func() {
					t.Log(transportInstance.Close())
				})
				type MockState uint8
				const (
					RESET MockState = iota
					APPLICATION_FILTER_1
					APPLICATION_FILTER_2
					INTERFACE_OPTIONS_3
					INTERFACE_OPTIONS_1_PUN
					INTERFACE_OPTIONS_1
					DONE
				)
				currentState := atomic.Value{}
				currentState.Store(RESET)
				stateChangeMutex := sync.Mutex{}
				transportInstance.(*test.TransportInstance).SetWriteInterceptor(func(transportInstance *test.TransportInstance, data []byte) {
					t.Logf("reacting to\n%s", hex.Dump(data))
					stateChangeMutex.Lock()
					defer stateChangeMutex.Unlock()
					switch currentState.Load().(MockState) {
					case RESET:
						t.Log("Dispatching reset echo")
						transportInstance.FillReadBuffer([]byte("~~~\r"))
						currentState.Store(APPLICATION_FILTER_1)
					case APPLICATION_FILTER_1:
						t.Log("Dispatching app1 echo and confirm")
						transportInstance.FillReadBuffer([]byte("@A32100FF\r"))
						transportInstance.FillReadBuffer([]byte("322100AD\r\n"))
						currentState.Store(APPLICATION_FILTER_2)
					case APPLICATION_FILTER_2:
						t.Log("Dispatching app2 echo and confirm")
						transportInstance.FillReadBuffer([]byte("@A32200FF\r"))
						transportInstance.FillReadBuffer([]byte("322200AC\r\n"))
						currentState.Store(INTERFACE_OPTIONS_3)
					case INTERFACE_OPTIONS_3:
						t.Log("Dispatching interface 3 echo and confirm")
						transportInstance.FillReadBuffer([]byte("@A342000A\r"))
						transportInstance.FillReadBuffer([]byte("3242008C\r\n"))
						currentState.Store(INTERFACE_OPTIONS_1_PUN)
					case INTERFACE_OPTIONS_1_PUN:
						t.Log("Dispatching interface 1 PUN echo and confirm???")
						transportInstance.FillReadBuffer([]byte("@A3410079\r"))
						transportInstance.FillReadBuffer([]byte("3241008D\r\n"))
						currentState.Store(INTERFACE_OPTIONS_1)
					case INTERFACE_OPTIONS_1:
						t.Log("Dispatching interface 1 echo and confirm???")
						transportInstance.FillReadBuffer([]byte("@A3300079\r"))
						transportInstance.FillReadBuffer([]byte("3230009E\r\n"))
						currentState.Store(DONE)
					case DONE:
						t.Log("Connection dance done")

						t.Log("Dispatching 3 MMI segments")
						transportInstance.FillReadBuffer([]byte("86020200F900FF0094120006000000000000000008000000000000000000CA\r\n"))
						transportInstance.FillReadBuffer([]byte("86020200F900FF580000000000000000000000000000000000000000000026\r\n"))
						transportInstance.FillReadBuffer([]byte("86020200F700FFB00000000000000000000000000000000000000000D0\r\n"))

						t.Log("Dispatching manufacturer")
						transportInstance.FillReadBuffer([]byte("g.890050435F434E49454422\r\n"))
					}
				})
				err = transport.AddPreregisteredInstances(transportUrl, transportInstance)
				require.NoError(t, err)
				driver := NewDriver(_options...)
				t.Cleanup(func() {
					t.Log(driver.Close())
				})
				connection, err := driver.GetConnection(t.Context(), transportUrl, map[string]transports.Transport{"test": transport}, map[string][]string{})
				require.NoError(t, err)
				fields.connection = connection
				t.Cleanup(func() {
					t.Log(fields.connection.Close())
				})

				args.ctx = testutils.TestContext(t)
				var cancelFunc context.CancelFunc
				args.ctx, cancelFunc = context.WithTimeout(args.ctx, 20*time.Second)
				t.Cleanup(cancelFunc)
			},
			wantResponseCode: apiModel.PlcResponseCode_OK,
			wantQueryResults: []apiModel.PlcBrowseItem{
				&spiModel.DefaultPlcBrowseItem{
					Tag:      NewCALIdentifyTag(readWriteModel.NewUnitAddress(2), nil, readWriteModel.Attribute_Manufacturer, 1),
					Name:     "testQuery",
					Readable: true,
					Options: map[string]apiValues.PlcValue{
						"CurrentValue": spiValues.NewPlcSTRING("PC_CNIED"),
					},
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.setup != nil {
				tt.setup(t, &tt.fields, &tt.args)
				t.Log("Setup done")
			}
			m := &Browser{
				DefaultBrowser:  tt.fields.DefaultBrowser,
				connection:      tt.fields.connection,
				sequenceCounter: tt.fields.sequenceCounter,
				log:             testutils.ProduceTestingLogger(t),
			}
			gotResponseCode, gotQueryResults := m.browseUnitInfo(tt.args.ctx, tt.args.interceptor, tt.args.queryName, tt.args.query)
			assert.Equalf(t, tt.wantResponseCode, gotResponseCode, "browseUnitInfo(%v, %v, %v, %v)", tt.args.ctx, tt.args.interceptor != nil, tt.args.queryName, tt.args.query)
			assert.Equalf(t, tt.wantQueryResults, gotQueryResults, "browseUnitInfo(%v, %v, %v, %v)", tt.args.ctx, tt.args.interceptor != nil, tt.args.queryName, tt.args.query)
			if m.connection != nil && m.connection.IsConnected() {
				t.Log("Closing connection")
				t.Log(m.connection.Close())
			}
		})
	}
}

func TestBrowser_extractUnits(t *testing.T) {
	type fields struct {
		DefaultBrowser  _default.DefaultBrowser
		connection      plc4go.PlcConnection
		sequenceCounter uint8
	}
	type args struct {
		ctx                          context.Context
		query                        *unitInfoQuery
		getInstalledUnitAddressBytes func(ctx context.Context) (map[byte]any, error)
	}
	tests := []struct {
		name    string
		fields  fields
		args    args
		setup   func(t *testing.T, fields *fields, args *args)
		want    []readWriteModel.UnitAddress
		want1   bool
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "one unit",
			args: args{
				query: &unitInfoQuery{
					unitAddress: readWriteModel.NewUnitAddress(2),
				},
			},
			setup: func(t *testing.T, fields *fields, args *args) {
				args.ctx = testutils.TestContext(t)
				var cancelFunc context.CancelFunc
				args.ctx, cancelFunc = context.WithTimeout(args.ctx, 20*time.Second)
				t.Cleanup(cancelFunc)
			},
			want:    []readWriteModel.UnitAddress{readWriteModel.NewUnitAddress(2)},
			want1:   false,
			wantErr: assert.NoError,
		},
		{
			name: "all units error",
			args: args{
				query: &unitInfoQuery{},
				getInstalledUnitAddressBytes: func(ctx context.Context) (map[byte]any, error) {
					return nil, errors.New("not today")
				},
			},
			wantErr: assert.Error,
		},
		{
			name: "all units",
			args: args{
				query: &unitInfoQuery{},
				getInstalledUnitAddressBytes: func(ctx context.Context) (map[byte]any, error) {
					return map[byte]any{0xAF: true, 0xFE: true}, nil
				},
			},
			want:    []readWriteModel.UnitAddress{readWriteModel.NewUnitAddress(0xAF), readWriteModel.NewUnitAddress(0xFE)},
			want1:   true,
			wantErr: assert.NoError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.setup != nil {
				tt.setup(t, &tt.fields, &tt.args)
			}
			m := Browser{
				DefaultBrowser:  tt.fields.DefaultBrowser,
				connection:      tt.fields.connection,
				sequenceCounter: tt.fields.sequenceCounter,
				log:             testutils.ProduceTestingLogger(t),
			}
			got, got1, err := m.extractUnits(tt.args.ctx, tt.args.query, tt.args.getInstalledUnitAddressBytes)
			if !tt.wantErr(t, err, fmt.Sprintf("extractUnits(%v, \n%v, func())", tt.args.ctx, tt.args.query)) {
				return
			}
			assert.Equalf(t, tt.want, got, "extractUnits(%v, \n%v, func())", tt.args.ctx, tt.args.query)
			assert.Equalf(t, tt.want1, got1, "extractUnits(%v, \n%v, func())", tt.args.ctx, tt.args.query)
		})
	}
}

func TestBrowser_extractAttributes(t *testing.T) {
	type fields struct {
		DefaultBrowser  _default.DefaultBrowser
		connection      plc4go.PlcConnection
		sequenceCounter uint8
	}
	type args struct {
		query *unitInfoQuery
	}
	tests := []struct {
		name   string
		fields fields
		args   args
		want   []readWriteModel.Attribute
		want1  bool
	}{
		{
			name: "one attribute",
			args: args{
				query: &unitInfoQuery{attribute: func() *readWriteModel.Attribute {
					attributeType := readWriteModel.Attribute_Type
					return &attributeType
				}()},
			},
			want:  []readWriteModel.Attribute{readWriteModel.Attribute_Type},
			want1: false,
		},
		{
			name: "all attributes",
			args: args{
				query: &unitInfoQuery{},
			},
			want:  readWriteModel.AttributeValues,
			want1: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := Browser{
				DefaultBrowser:  tt.fields.DefaultBrowser,
				connection:      tt.fields.connection,
				sequenceCounter: tt.fields.sequenceCounter,
				log:             testutils.ProduceTestingLogger(t),
			}
			got, got1 := m.extractAttributes(tt.args.query)
			assert.Equalf(t, tt.want, got, "extractAttributes(\n%v)", tt.args.query)
			assert.Equalf(t, tt.want1, got1, "extractAttributes(\n%v)", tt.args.query)
		})
	}
}

func TestBrowser_getInstalledUnitAddressBytes(t *testing.T) {
	t.Skip("skipping test because for some reason it is getting stuck") // TODO: fix this test
	type fields struct {
		DefaultBrowser  _default.DefaultBrowser
		connection      plc4go.PlcConnection
		sequenceCounter uint8
	}
	type args struct {
		ctx context.Context
	}
	tests := []struct {
		name    string
		fields  fields
		args    args
		setup   func(t *testing.T, fields *fields, args *args)
		want    map[byte]any
		wantErr assert.ErrorAssertionFunc
	}{
		{
			name: "get units",
			setup: func(t *testing.T, fields *fields, args *args) {
				_options := testutils.EnrichOptionsWithOptionsForTesting(t)

				transport := test.NewTransport(_options...)
				transportUrl := url.URL{Scheme: "test"}
				transportInstance, err := transport.CreateTransportInstance(transportUrl, map[string][]string{"simulatedLatency": {"0ms"}}, _options...)
				require.NoError(t, err)
				t.Cleanup(func() {
					t.Log(transportInstance.Close())
				})
				type MockState uint8
				const (
					RESET MockState = iota
					APPLICATION_FILTER_1
					APPLICATION_FILTER_2
					INTERFACE_OPTIONS_3
					INTERFACE_OPTIONS_1_PUN
					INTERFACE_OPTIONS_1
					DONE
				)
				var currentState atomic.Value
				currentState.Store(RESET)
				stateChangeMutex := sync.Mutex{}
				transportInstance.(*test.TransportInstance).SetWriteInterceptor(func(transportInstance *test.TransportInstance, data []byte) {
					t.Logf("reacting to \n%s", hex.Dump(data))
					t.Logf("current state %d", currentState.Load())
					stateChangeMutex.Lock()
					defer stateChangeMutex.Unlock()
					switch currentState.Load().(MockState) {
					case RESET:
						t.Log("Dispatching reset echo")
						transportInstance.FillReadBuffer([]byte("~~~\r"))
						currentState.Store(APPLICATION_FILTER_1)
					case APPLICATION_FILTER_1:
						t.Log("Dispatching app1 echo and confirm")
						transportInstance.FillReadBuffer([]byte("@A32100FF\r"))
						transportInstance.FillReadBuffer([]byte("322100AD\r\n"))
						currentState.Store(APPLICATION_FILTER_2)
					case APPLICATION_FILTER_2:
						t.Log("Dispatching app2 echo and confirm")
						transportInstance.FillReadBuffer([]byte("@A32200FF\r"))
						transportInstance.FillReadBuffer([]byte("322200AC\r\n"))
						currentState.Store(INTERFACE_OPTIONS_3)
					case INTERFACE_OPTIONS_3:
						t.Log("Dispatching interface 3 echo and confirm")
						transportInstance.FillReadBuffer([]byte("@A342000A\r"))
						transportInstance.FillReadBuffer([]byte("3242008C\r\n"))
						currentState.Store(INTERFACE_OPTIONS_1_PUN)
					case INTERFACE_OPTIONS_1_PUN:
						t.Log("Dispatching interface 1 PUN echo and confirm???")
						transportInstance.FillReadBuffer([]byte("@A3410079\r"))
						transportInstance.FillReadBuffer([]byte("3241008D\r\n"))
						currentState.Store(INTERFACE_OPTIONS_1)
					case INTERFACE_OPTIONS_1:
						t.Log("Dispatching interface 1 echo and confirm???")
						transportInstance.FillReadBuffer([]byte("@A3300079\r"))
						transportInstance.FillReadBuffer([]byte("3230009E\r\n"))
						currentState.Store(DONE)
					case DONE:
						t.Log("Connection dance done")

						t.Log("Dispatching 3 MMI segments")
						transportInstance.FillReadBuffer([]byte("86020200F900FF0094120006000000000000000008000000000000000000CA\r\n"))
						transportInstance.FillReadBuffer([]byte("86020200F900FF580000000000000000000000000000000000000000000026\r\n"))
						transportInstance.FillReadBuffer([]byte("86020200F700FFB00000000000000000000000000000000000000000D0\r\n"))
					}
				})
				require.NoError(t, transport.AddPreregisteredInstances(transportUrl, transportInstance))
				driver := NewDriver(_options...)
				t.Cleanup(func() {
					t.Log(driver.Close())
				})
				connection, err := driver.GetConnection(t.Context(), transportUrl, map[string]transports.Transport{"test": transport}, map[string][]string{})
				require.NoError(t, err)
				fields.connection = connection
				t.Cleanup(func() {
					t.Log("shutting down connection")
					t.Log(fields.connection.Close())
				})

				args.ctx = testutils.TestContext(t)
				var cancelFunc context.CancelFunc
				args.ctx, cancelFunc = context.WithTimeout(args.ctx, 20*time.Second)
				t.Cleanup(cancelFunc)
			},
			want: map[byte]any{
				1:  true,
				2:  true,
				3:  true,
				4:  true,
				6:  true,
				12: true,
				13: true,
				49: true,
			},
			wantErr: assert.NoError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				if tt.setup != nil {
					tt.setup(t, &tt.fields, &tt.args)
				}
				m := Browser{
					DefaultBrowser:  tt.fields.DefaultBrowser,
					connection:      tt.fields.connection,
					sequenceCounter: tt.fields.sequenceCounter,
					log:             testutils.ProduceTestingLogger(t),
				}
				got, err := m.getInstalledUnitAddressBytes(tt.args.ctx)
				if !tt.wantErr(t, err, fmt.Sprintf("getInstalledUnitAddressBytes(%v)", tt.args.ctx)) {
					return
				}
				assert.Equalf(t, tt.want, got, "getInstalledUnitAddressBytes(%v)", tt.args.ctx)
			})
		})
	}
}

type fakeMMIReader struct {
	readFn func(ctx context.Context, readRequest apiModel.PlcReadRequest) <-chan apiModel.PlcReadRequestResult
}

func (f *fakeMMIReader) Read(ctx context.Context, readRequest apiModel.PlcReadRequest) <-chan apiModel.PlcReadRequestResult {
	return f.readFn(ctx, readRequest)
}

type fakeMMISubscriber struct {
	mu           sync.RWMutex
	consumers    map[*spiModel.DefaultPlcConsumerRegistration]apiModel.PlcSubscriptionEventConsumer
	registered   chan struct{}
	registerOnce sync.Once
	unregistered atomic.Bool
	unsubscribed atomic.Bool
	unsubCtxLive atomic.Bool
}

func newFakeMMISubscriber() *fakeMMISubscriber {
	return &fakeMMISubscriber{
		consumers:  make(map[*spiModel.DefaultPlcConsumerRegistration]apiModel.PlcSubscriptionEventConsumer),
		registered: make(chan struct{}),
	}
}

func (f *fakeMMISubscriber) Subscribe(_ context.Context, req apiModel.PlcSubscriptionRequest) <-chan apiModel.PlcSubscriptionRequestResult {
	ch := make(chan apiModel.PlcSubscriptionRequestResult, 1)
	responseCodes := map[string]apiModel.PlcResponseCode{}
	handles := map[string]apiModel.PlcSubscriptionHandle{}
	for _, name := range req.GetTagNames() {
		responseCodes[name] = apiModel.PlcResponseCode_OK
		handles[name] = spiModel.NewDefaultPlcSubscriptionHandle(f)
	}
	ch <- spiModel.NewDefaultPlcSubscriptionRequestResult(
		req,
		spiModel.NewDefaultPlcSubscriptionResponse(req, responseCodes, handles),
		nil,
	)
	return ch
}

func (f *fakeMMISubscriber) Unsubscribe(ctx context.Context, req apiModel.PlcUnsubscriptionRequest) <-chan apiModel.PlcUnsubscriptionRequestResult {
	f.unsubscribed.Store(true)
	f.unsubCtxLive.Store(ctx.Err() == nil)
	ch := make(chan apiModel.PlcUnsubscriptionRequestResult, 1)
	ch <- spiModel.NewDefaultPlcUnsubscriptionRequestResult(req, spiModel.NewDefaultPlcUnsubscriptionResponse(req), nil)
	return ch
}

func (f *fakeMMISubscriber) Register(consumer apiModel.PlcSubscriptionEventConsumer, handles []apiModel.PlcSubscriptionHandle) apiModel.PlcConsumerRegistration {
	f.mu.Lock()
	reg := spiModel.NewDefaultPlcConsumerRegistration(f, consumer, handles...)
	f.consumers[reg.(*spiModel.DefaultPlcConsumerRegistration)] = consumer
	f.mu.Unlock()
	f.registerOnce.Do(func() { close(f.registered) })
	return reg
}

func (f *fakeMMISubscriber) Unregister(registration apiModel.PlcConsumerRegistration) {
	f.mu.Lock()
	delete(f.consumers, registration.(*spiModel.DefaultPlcConsumerRegistration))
	f.unregistered.Store(true)
	f.mu.Unlock()
}

func (f *fakeMMISubscriber) deliver(event apiModel.PlcSubscriptionEvent) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	for _, consumer := range f.consumers {
		consumer(event)
	}
}

type fakeMMIConnection struct {
	plc4go.PlcConnection
	reader     spi.PlcReader
	subscriber spi.PlcSubscriber
}

func (f *fakeMMIConnection) ReadRequestBuilder() apiModel.PlcReadRequestBuilder {
	return spiModel.NewDefaultPlcReadRequestBuilder(NewTagHandler(), f.reader)
}

func (f *fakeMMIConnection) SubscriptionRequestBuilder() apiModel.PlcSubscriptionRequestBuilder {
	return spiModel.NewDefaultPlcSubscriptionRequestBuilder(NewTagHandler(), NewValueHandler(), f.subscriber)
}

func (f *fakeMMIConnection) UnsubscriptionRequestBuilder() apiModel.PlcUnsubscriptionRequestBuilder {
	return spiModel.NewDefaultPlcUnsubscriptionRequestBuilder()
}

func mmiBlockValue(blockStart byte, states map[int]readWriteModel.GAVState) apiValues.PlcValue {
	count := 88
	if blockStart == 176 {
		count = 80
	}
	list := make([]apiValues.PlcValue, count)
	for i := range list {
		state := readWriteModel.GAVState_DOES_NOT_EXIST
		if s, ok := states[int(blockStart)+i]; ok {
			state = s
		}
		list[i] = spiValues.NewPlcSTRING(state.PLC4XEnumName())
	}
	return spiValues.NewPlcStruct(map[string]apiValues.PlcValue{
		"application": spiValues.NewPlcSTRING("NETWORK_CONTROL"),
		"blockStart":  spiValues.NewPlcBYTE(blockStart),
		"values":      spiValues.NewPlcList(list),
	})
}

func mmiSubscriptionEvent(blockStart byte, states map[int]readWriteModel.GAVState) apiModel.PlcSubscriptionEvent {
	event := NewSubscriptionEvent(
		map[string]apiModel.PlcTag{},
		map[string]apiModel.PlcSubscriptionType{"installationMMIMonitor": apiModel.SubscriptionEvent},
		map[string]time.Duration{},
		map[string]apiModel.PlcResponseCode{"installationMMIMonitor": apiModel.PlcResponseCode_OK},
		map[string]string{"installationMMIMonitor": "status/binary/NETWORK_CONTROL"},
		map[string]string{"installationMMIMonitor": "u0"},
		map[string]apiValues.PlcValue{"installationMMIMonitor": mmiBlockValue(blockStart, states)},
	)
	return &event
}

// Reproduces the hang when the subscription delivers blocks 88 and 176 before the read request
// finishes with block 0. Previously, the read goroutine set blockOffset0Received = true without
// waking the select loop, so getInstalledUnitAddressBytes blocked until ctx timed out.
func TestBrowser_getInstalledUnitAddressBytes_ReadBlock0AfterSubscriptionBlocks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		subscriber := newFakeMMISubscriber()
		readStarted := make(chan struct{})
		releaseRead := make(chan struct{})
		reader := &fakeMMIReader{
			readFn: func(ctx context.Context, readRequest apiModel.PlcReadRequest) <-chan apiModel.PlcReadRequestResult {
				ch := make(chan apiModel.PlcReadRequestResult, 1)
				go func() {
					close(readStarted)
					select {
					case <-releaseRead:
					case <-ctx.Done():
						ch <- spiModel.NewDefaultPlcReadRequestResult(readRequest, nil, ctx.Err())
						return
					}
					resp := spiModel.NewDefaultPlcReadResponse(
						readRequest,
						map[string]apiModel.PlcResponseCode{"installationMMI": apiModel.PlcResponseCode_OK},
						map[string]apiValues.PlcValue{
							"installationMMI": mmiBlockValue(0, map[int]readWriteModel.GAVState{
								2: readWriteModel.GAVState_ON,
								5: readWriteModel.GAVState_OFF,
								6: readWriteModel.GAVState_DOES_NOT_EXIST,
								7: readWriteModel.GAVState_ERROR,
							}),
						},
					)
					ch <- spiModel.NewDefaultPlcReadRequestResult(readRequest, resp, nil)
				}()
				return ch
			},
		}
		browser := &Browser{
			connection: &fakeMMIConnection{reader: reader, subscriber: subscriber},
			log:        zerolog.Nop(),
		}

		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Minute)
		defer cancel()

		type callResult struct {
			units map[byte]any
			err   error
		}
		done := make(chan callResult, 1)
		go func() {
			units, err := browser.getInstalledUnitAddressBytes(ctx)
			done <- callResult{units: units, err: err}
		}()

		<-subscriber.registered
		<-readStarted

		// Deliver follow-up blocks 88 and 176 first and wait until getInstalledUnitAddressBytes
		// is durably blocked waiting for block 0.
		subscriber.deliver(mmiSubscriptionEvent(88, map[int]readWriteModel.GAVState{
			90: readWriteModel.GAVState_ON,
		}))
		subscriber.deliver(mmiSubscriptionEvent(176, map[int]readWriteModel.GAVState{
			200: readWriteModel.GAVState_OFF,
			255: readWriteModel.GAVState_ON,
		}))
		synctest.Wait()

		// Now let the read goroutine deliver block 0.
		close(releaseRead)
		res := <-done
		require.NoError(t, res.err)
		assert.Equal(t, map[byte]any{
			2:   true,
			5:   true,
			90:  true,
			200: true,
			255: true,
		}, res.units)
		assert.True(t, subscriber.unregistered.Load())
		assert.True(t, subscriber.unsubscribed.Load())
		assert.True(t, subscriber.unsubCtxLive.Load(), "unsubscribe must run with an uncancelled context")
	})
}

// Reproduces the concurrent map write and block-flag data race between the read goroutine and
// concurrent subscription event deliveries (including duplicate block 0, 88, and 176 deliveries).
// Run with `go test -race` to detect the data race on regressions.
func TestBrowser_getInstalledUnitAddressBytes_ConcurrentReadAndSubscriptionRace(t *testing.T) {
	for range 50 {
		subscriber := newFakeMMISubscriber()
		start := make(chan struct{})
		readStarted := make(chan struct{})
		reader := &fakeMMIReader{
			readFn: func(ctx context.Context, readRequest apiModel.PlcReadRequest) <-chan apiModel.PlcReadRequestResult {
				ch := make(chan apiModel.PlcReadRequestResult, 1)
				go func() {
					close(readStarted)
					select {
					case <-start:
					case <-ctx.Done():
						ch <- spiModel.NewDefaultPlcReadRequestResult(readRequest, nil, ctx.Err())
						return
					}
					resp := spiModel.NewDefaultPlcReadResponse(
						readRequest,
						map[string]apiModel.PlcResponseCode{"installationMMI": apiModel.PlcResponseCode_OK},
						map[string]apiValues.PlcValue{
							"installationMMI": mmiBlockValue(0, map[int]readWriteModel.GAVState{
								1:  readWriteModel.GAVState_ON,
								10: readWriteModel.GAVState_OFF,
							}),
						},
					)
					ch <- spiModel.NewDefaultPlcReadRequestResult(readRequest, resp, nil)
				}()
				return ch
			},
		}
		browser := &Browser{
			connection: &fakeMMIConnection{reader: reader, subscriber: subscriber},
			log:        zerolog.Nop(),
		}

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)

		var subWg sync.WaitGroup
		type callResult struct {
			units map[byte]any
			err   error
		}
		done := make(chan callResult, 1)
		go func() {
			units, err := browser.getInstalledUnitAddressBytes(ctx)
			done <- callResult{units: units, err: err}
		}()

		<-subscriber.registered
		<-readStarted

		events := []apiModel.PlcSubscriptionEvent{
			mmiSubscriptionEvent(0, map[int]readWriteModel.GAVState{1: readWriteModel.GAVState_ON, 10: readWriteModel.GAVState_OFF}),
			mmiSubscriptionEvent(88, map[int]readWriteModel.GAVState{88: readWriteModel.GAVState_ON, 120: readWriteModel.GAVState_OFF}),
			mmiSubscriptionEvent(176, map[int]readWriteModel.GAVState{176: readWriteModel.GAVState_ON, 250: readWriteModel.GAVState_OFF}),
			mmiSubscriptionEvent(88, map[int]readWriteModel.GAVState{88: readWriteModel.GAVState_ON, 120: readWriteModel.GAVState_OFF}),
			mmiSubscriptionEvent(176, map[int]readWriteModel.GAVState{176: readWriteModel.GAVState_ON, 250: readWriteModel.GAVState_OFF}),
		}
		for _, event := range events {
			subWg.Go(func() {
				<-start
				subscriber.deliver(event)
			})
		}

		close(start)
		res := <-done
		subWg.Wait()
		cancel()

		require.NoError(t, res.err)
		assert.Equal(t, map[byte]any{
			1:   true,
			10:  true,
			88:  true,
			120: true,
			176: true,
			250: true,
		}, res.units)
	}
}

// Verifies that cancelling ctx while the read is still in flight cancels the read context,
// waits for the read goroutine to finish, unregisters the consumer, and unsubscribes.
func TestBrowser_getInstalledUnitAddressBytes_CancelWaitsForReadGoroutine(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		subscriber := newFakeMMISubscriber()
		readStarted := make(chan struct{})
		readCtxDone := make(chan struct{})
		releaseRead := make(chan struct{})
		reader := &fakeMMIReader{
			readFn: func(ctx context.Context, readRequest apiModel.PlcReadRequest) <-chan apiModel.PlcReadRequestResult {
				ch := make(chan apiModel.PlcReadRequestResult, 1)
				go func() {
					close(readStarted)
					<-ctx.Done()
					close(readCtxDone)
					<-releaseRead
					ch <- spiModel.NewDefaultPlcReadRequestResult(readRequest, nil, ctx.Err())
				}()
				return ch
			},
		}
		browser := &Browser{
			connection: &fakeMMIConnection{reader: reader, subscriber: subscriber},
			log:        zerolog.Nop(),
		}

		ctx, cancel := context.WithCancel(t.Context())
		type callResult struct {
			units map[byte]any
			err   error
		}
		done := make(chan callResult, 1)
		go func() {
			units, err := browser.getInstalledUnitAddressBytes(ctx)
			done <- callResult{units: units, err: err}
		}()

		<-subscriber.registered
		<-readStarted
		subscriber.deliver(mmiSubscriptionEvent(88, map[int]readWriteModel.GAVState{89: readWriteModel.GAVState_ON}))
		synctest.Wait()

		cancel()
		<-readCtxDone
		synctest.Wait()
		select {
		case res := <-done:
			t.Fatalf("getInstalledUnitAddressBytes returned before read goroutine finished: %+v", res)
		default:
		}

		close(releaseRead)
		res := <-done
		require.ErrorIs(t, res.err, context.Canceled)
		assert.Nil(t, res.units)
		assert.True(t, subscriber.unregistered.Load())
		assert.True(t, subscriber.unsubscribed.Load())
		assert.True(t, subscriber.unsubCtxLive.Load(), "unsubscribe must run with an uncancelled context")
	})
}

// Verifies that receiving all three blocks via the subscription cancels an in-flight slow read
// immediately instead of waiting for the 2-second read timeout.
func TestBrowser_getInstalledUnitAddressBytes_AllBlocksViaSubscriptionCancelsSlowRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		subscriber := newFakeMMISubscriber()
		readStarted := make(chan struct{})
		readCtxDone := make(chan struct{})
		reader := &fakeMMIReader{
			readFn: func(ctx context.Context, readRequest apiModel.PlcReadRequest) <-chan apiModel.PlcReadRequestResult {
				ch := make(chan apiModel.PlcReadRequestResult, 1)
				go func() {
					close(readStarted)
					<-ctx.Done()
					close(readCtxDone)
					ch <- spiModel.NewDefaultPlcReadRequestResult(readRequest, nil, ctx.Err())
				}()
				return ch
			},
		}
		browser := &Browser{
			connection: &fakeMMIConnection{reader: reader, subscriber: subscriber},
			log:        zerolog.Nop(),
		}

		startedAt := time.Now()
		type callResult struct {
			units map[byte]any
			err   error
		}
		done := make(chan callResult, 1)
		go func() {
			units, err := browser.getInstalledUnitAddressBytes(t.Context())
			done <- callResult{units: units, err: err}
		}()

		<-subscriber.registered
		<-readStarted
		subscriber.deliver(mmiSubscriptionEvent(0, map[int]readWriteModel.GAVState{3: readWriteModel.GAVState_ON}))
		subscriber.deliver(mmiSubscriptionEvent(88, map[int]readWriteModel.GAVState{91: readWriteModel.GAVState_OFF}))
		subscriber.deliver(mmiSubscriptionEvent(176, map[int]readWriteModel.GAVState{180: readWriteModel.GAVState_ON}))

		res := <-done
		<-readCtxDone
		require.NoError(t, res.err)
		assert.Less(t, time.Since(startedAt), time.Second)
		assert.Equal(t, map[byte]any{3: true, 91: true, 180: true}, res.units)
	})
}

// Verifies that malformed blocks (unexpected blockStart, non-string element) do not pollute
// the result map, that overlong block 176 entries past 0xFF do not wrap around to unit 0,
// and that a non-OK read response falls back cleanly to subscription delivery.
func TestBrowser_getInstalledUnitAddressBytes_InvalidAndOverlongBlocks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		subscriber := newFakeMMISubscriber()
		reader := &fakeMMIReader{
			readFn: func(_ context.Context, readRequest apiModel.PlcReadRequest) <-chan apiModel.PlcReadRequestResult {
				ch := make(chan apiModel.PlcReadRequestResult, 1)
				resp := spiModel.NewDefaultPlcReadResponse(
					readRequest,
					map[string]apiModel.PlcResponseCode{"installationMMI": apiModel.PlcResponseCode_NOT_FOUND},
					map[string]apiValues.PlcValue{},
				)
				ch <- spiModel.NewDefaultPlcReadRequestResult(readRequest, resp, nil)
				return ch
			},
		}
		browser := &Browser{
			connection: &fakeMMIConnection{reader: reader, subscriber: subscriber},
			log:        zerolog.Nop(),
		}

		type callResult struct {
			units map[byte]any
			err   error
		}
		done := make(chan callResult, 1)
		go func() {
			units, err := browser.getInstalledUnitAddressBytes(t.Context())
			done <- callResult{units: units, err: err}
		}()

		<-subscriber.registered

		// Nil rootValue must be ignored without panicking.
		nilRootEvent := NewSubscriptionEvent(
			map[string]apiModel.PlcTag{},
			map[string]apiModel.PlcSubscriptionType{"installationMMIMonitor": apiModel.SubscriptionEvent},
			map[string]time.Duration{},
			map[string]apiModel.PlcResponseCode{"installationMMIMonitor": apiModel.PlcResponseCode_OK},
			map[string]string{"installationMMIMonitor": "status/binary/NETWORK_CONTROL"},
			map[string]string{"installationMMIMonitor": "u0"},
			map[string]apiValues.PlcValue{"installationMMIMonitor": nil},
		)
		subscriber.deliver(&nilRootEvent)

		// Unexpected blockStart must be ignored.
		subscriber.deliver(mmiSubscriptionEvent(1, map[int]readWriteModel.GAVState{1: readWriteModel.GAVState_ON}))

		// Malformed element (non-string or nil) mid-block must drop the entire block without recording earlier entries.
		malformedEvent := NewSubscriptionEvent(
			map[string]apiModel.PlcTag{},
			map[string]apiModel.PlcSubscriptionType{"installationMMIMonitor": apiModel.SubscriptionEvent},
			map[string]time.Duration{},
			map[string]apiModel.PlcResponseCode{"installationMMIMonitor": apiModel.PlcResponseCode_OK},
			map[string]string{"installationMMIMonitor": "status/binary/NETWORK_CONTROL"},
			map[string]string{"installationMMIMonitor": "u0"},
			map[string]apiValues.PlcValue{
				"installationMMIMonitor": spiValues.NewPlcStruct(map[string]apiValues.PlcValue{
					"application": spiValues.NewPlcSTRING("NETWORK_CONTROL"),
					"blockStart":  spiValues.NewPlcBYTE(88),
					"values": spiValues.NewPlcList([]apiValues.PlcValue{
						spiValues.NewPlcSTRING(readWriteModel.GAVState_ON.PLC4XEnumName()),
						spiValues.NewPlcList(nil),
					}),
				}),
			},
		)
		subscriber.deliver(&malformedEvent)

		nilElemEvent := NewSubscriptionEvent(
			map[string]apiModel.PlcTag{},
			map[string]apiModel.PlcSubscriptionType{"installationMMIMonitor": apiModel.SubscriptionEvent},
			map[string]time.Duration{},
			map[string]apiModel.PlcResponseCode{"installationMMIMonitor": apiModel.PlcResponseCode_OK},
			map[string]string{"installationMMIMonitor": "status/binary/NETWORK_CONTROL"},
			map[string]string{"installationMMIMonitor": "u0"},
			map[string]apiValues.PlcValue{
				"installationMMIMonitor": spiValues.NewPlcStruct(map[string]apiValues.PlcValue{
					"application": spiValues.NewPlcSTRING("NETWORK_CONTROL"),
					"blockStart":  spiValues.NewPlcBYTE(88),
					"values": spiValues.NewPlcList([]apiValues.PlcValue{
						spiValues.NewPlcSTRING(readWriteModel.GAVState_ON.PLC4XEnumName()),
						nil,
					}),
				}),
			},
		)
		subscriber.deliver(&nilElemEvent)

		// Overlong block 176 (88 entries) must record 255 and ignore index >= 80 instead of wrapping to 0.
		overlongValues := make([]apiValues.PlcValue, 88)
		for i := range overlongValues {
			overlongValues[i] = spiValues.NewPlcSTRING(readWriteModel.GAVState_DOES_NOT_EXIST.PLC4XEnumName())
		}
		overlongValues[79] = spiValues.NewPlcSTRING(readWriteModel.GAVState_ON.PLC4XEnumName())
		overlongValues[80] = spiValues.NewPlcSTRING(readWriteModel.GAVState_ON.PLC4XEnumName())
		overlongEvent := NewSubscriptionEvent(
			map[string]apiModel.PlcTag{},
			map[string]apiModel.PlcSubscriptionType{"installationMMIMonitor": apiModel.SubscriptionEvent},
			map[string]time.Duration{},
			map[string]apiModel.PlcResponseCode{"installationMMIMonitor": apiModel.PlcResponseCode_OK},
			map[string]string{"installationMMIMonitor": "status/binary/NETWORK_CONTROL"},
			map[string]string{"installationMMIMonitor": "u0"},
			map[string]apiValues.PlcValue{
				"installationMMIMonitor": spiValues.NewPlcStruct(map[string]apiValues.PlcValue{
					"application": spiValues.NewPlcSTRING("NETWORK_CONTROL"),
					"blockStart":  spiValues.NewPlcBYTE(176),
					"values":      spiValues.NewPlcList(overlongValues),
				}),
			},
		)
		subscriber.deliver(&overlongEvent)

		// Deliver valid blocks 0 and 88 via subscription (since read returned NOT_FOUND).
		subscriber.deliver(mmiSubscriptionEvent(0, map[int]readWriteModel.GAVState{4: readWriteModel.GAVState_ON}))
		subscriber.deliver(mmiSubscriptionEvent(88, map[int]readWriteModel.GAVState{92: readWriteModel.GAVState_OFF}))

		res := <-done
		require.NoError(t, res.err)
		assert.Equal(t, map[byte]any{4: true, 92: true, 255: true}, res.units)
	})
}

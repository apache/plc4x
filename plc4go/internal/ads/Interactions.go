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
	"runtime/debug"
	"time"

	adsModel "github.com/apache/plc4x/plc4go/internal/ads/model"
	"github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

func (m *Connection) ExecuteAdsReadDeviceInfoRequest(ctx context.Context) (model.AdsReadDeviceInfoResponse, error) {
	responseChannel := make(chan model.AmsPacket, 1)
	m.wg.Go(func() {
		defer func() {
			if err := recover(); err != nil {
				m.log.Error().
					Str("stack", string(debug.Stack())).
					Interface("err", err).
					Msg("panic-ed")
			}
		}()
		request := m.NewAdsReadDeviceInfoRequest()
		if err := m.messageCodec.SendRequest(ctx, "ads_read_device_info_request", request, func(message spi.Message) bool {
			amsTcpPacket, ok := message.(model.AmsTCPPacket)
			if !ok {
				return false
			}
			return amsTcpPacket.GetUserdata().GetInvokeId() == request.GetUserdata().GetInvokeId()
		}, func(message spi.Message) error {
			responseChannel <- message.(model.AmsTCPPacket).GetUserdata()
			return nil
		}, func(err error) error {
			m.log.Debug().Err(err).Msg("error during send request")
			return nil
		}); err != nil {
			m.log.Debug().Err(err).Msg("error during send request")
			close(responseChannel)
		}
	})
	response, err := ReadWithTimeout[model.AdsReadDeviceInfoResponse](ctx, responseChannel, m.requestTimeout())
	if err != nil {
		return nil, errors.Wrap(err, "error reading device info")
	}
	return response, nil
}

func (m *Connection) ExecuteAdsReadRequest(ctx context.Context, indexGroup uint32, indexOffset uint32, length uint32) (model.AdsReadResponse, error) {
	responseChannel := make(chan model.AmsPacket, 1)
	m.wg.Go(func() {
		defer func() {
			if err := recover(); err != nil {
				m.log.Error().
					Str("stack", string(debug.Stack())).
					Interface("err", err).
					Msg("panic-ed")
			}
		}()
		request := m.NewAdsReadRequest(indexGroup, indexOffset, length)
		if err := m.messageCodec.SendRequest(ctx, "ads_read_request", request, func(message spi.Message) bool {
			amsTcpPacket, ok := message.(model.AmsTCPPacket)
			if !ok {
				return false
			}
			return amsTcpPacket.GetUserdata().GetInvokeId() == request.GetUserdata().GetInvokeId()
		}, func(message spi.Message) error {
			responseChannel <- message.(model.AmsTCPPacket).GetUserdata()
			return nil
		}, func(err error) error {
			m.log.Debug().Err(err).Msg("error during send request")
			return nil
		}); err != nil {
			m.log.Debug().Err(err).Msg("error during send request")
			close(responseChannel)
		}
	})
	response, err := ReadWithTimeout[model.AdsReadResponse](ctx, responseChannel, m.requestTimeout())
	if err != nil {
		return nil, errors.Wrap(err, "error reading")
	}
	return response, nil
}

func (m *Connection) ExecuteAdsWriteRequest(ctx context.Context, indexGroup uint32, indexOffset uint32, data []byte) (model.AdsWriteResponse, error) {
	responseChannel := make(chan model.AmsPacket, 1)
	m.wg.Go(func() {
		defer func() {
			if err := recover(); err != nil {
				m.log.Error().
					Str("stack", string(debug.Stack())).
					Interface("err", err).
					Msg("panic-ed")
			}
		}()
		request := m.NewAdsWriteRequest(indexGroup, indexOffset, data)
		if err := m.messageCodec.SendRequest(ctx, "execute_ads_write_request", request, func(message spi.Message) bool {
			amsTcpPacket, ok := message.(model.AmsTCPPacket)
			if !ok {
				return false
			}
			return amsTcpPacket.GetUserdata().GetInvokeId() == request.GetUserdata().GetInvokeId()
		}, func(message spi.Message) error {
			responseChannel <- message.(model.AmsTCPPacket).GetUserdata()
			return nil
		}, func(err error) error {
			m.log.Debug().Err(err).Msg("error during send request")
			return nil
		}); err != nil {
			m.log.Debug().Err(err).Msg("error during send request")
			close(responseChannel)
		}
	})
	response, err := ReadWithTimeout[model.AdsWriteResponse](ctx, responseChannel, m.requestTimeout())
	if err != nil {
		return nil, errors.Wrap(err, "error writing")
	}
	return response, nil
}

func (m *Connection) ExecuteAdsReadWriteRequest(ctx context.Context, indexGroup uint32, indexOffset uint32, readLength uint32, items []model.AdsMultiRequestItem, writeData []byte) (model.AdsReadWriteResponse, error) {
	responseChannel := make(chan model.AmsPacket, 1)
	m.wg.Go(func() {
		defer func() {
			if err := recover(); err != nil {
				m.log.Error().
					Str("stack", string(debug.Stack())).
					Interface("err", err).
					Msg("panic-ed")
			}
		}()
		request := m.NewAdsReadWriteRequest(indexGroup, indexOffset, readLength, items, writeData)
		if err := m.messageCodec.SendRequest(ctx, "ads_read_write_request", request, func(message spi.Message) bool {
			amsTcpPacket, ok := message.(model.AmsTCPPacket)
			if !ok {
				return false
			}
			return amsTcpPacket.GetUserdata().GetInvokeId() == request.GetUserdata().GetInvokeId()
		}, func(message spi.Message) error {
			responseChannel <- message.(model.AmsTCPPacket).GetUserdata()
			return nil
		}, func(err error) error {
			m.log.Debug().Err(err).Msg("error during send request")
			return nil
		}); err != nil {
			m.log.Debug().Err(err).Msg("error during send request")
			close(responseChannel)
		}
	})
	response, err := ReadWithTimeout[model.AdsReadWriteResponse](ctx, responseChannel, m.requestTimeout())
	if err != nil {
		return nil, errors.Wrap(err, "error writing")
	}
	return response, nil
}

func (m *Connection) ExecuteAdsAddDeviceNotificationRequest(ctx context.Context, indexGroup uint32, indexOffset uint32, length uint32, transmissionMode model.AdsTransMode, maxDelay uint32, cycleTime uint32) (model.AdsAddDeviceNotificationResponse, error) {
	responseChannel := make(chan model.AmsPacket, 1)
	m.wg.Go(func() {
		defer func() {
			if err := recover(); err != nil {
				m.log.Error().
					Str("stack", string(debug.Stack())).
					Interface("err", err).
					Msg("panic-ed")
			}
		}()
		request := m.NewAdsAddDeviceNotificationRequest(indexGroup, indexOffset, length, transmissionMode, maxDelay, cycleTime)
		if err := m.messageCodec.SendRequest(ctx, "ads_add_device_notification_request", request, func(message spi.Message) bool {
			amsTcpPacket, ok := message.(model.AmsTCPPacket)
			if !ok {
				return false
			}
			return amsTcpPacket.GetUserdata().GetInvokeId() == request.GetUserdata().GetInvokeId()
		}, func(message spi.Message) error {
			responseChannel <- message.(model.AmsTCPPacket).GetUserdata()
			return nil
		}, func(err error) error {
			return nil
		}); err != nil {
			m.log.Debug().Err(err).Msg("error during send request")
			close(responseChannel)
		}
	})
	response, err := ReadWithTimeout[model.AdsAddDeviceNotificationResponse](ctx, responseChannel, m.requestTimeout())
	if err != nil {
		return nil, errors.Wrap(err, "error writing")
	}
	return response, nil
}

func (m *Connection) ExecuteAdsDeleteDeviceNotificationRequest(ctx context.Context, notificationHandle uint32) (model.AdsDeleteDeviceNotificationResponse, error) {
	responseChannel := make(chan model.AmsPacket, 1)
	m.wg.Go(func() {
		defer func() {
			if err := recover(); err != nil {
				m.log.Error().
					Str("stack", string(debug.Stack())).
					Interface("err", err).
					Msg("panic-ed")
			}
		}()
		request := m.NewAdsDeleteDeviceNotificationRequest(notificationHandle)
		if err := m.messageCodec.SendRequest(ctx, "ads_delete_device_notification_request", request, func(message spi.Message) bool {
			amsTcpPacket, ok := message.(model.AmsTCPPacket)
			if !ok {
				return false
			}
			return amsTcpPacket.GetUserdata().GetInvokeId() == request.GetUserdata().GetInvokeId()
		}, func(message spi.Message) error {
			responseChannel <- message.(model.AmsTCPPacket).GetUserdata()
			return nil
		}, func(err error) error {
			m.log.Debug().Err(err).Msg("error during send request")
			return nil
		}); err != nil {
			m.log.Debug().Err(err).Msg("error during send request")
			close(responseChannel)
		}
	})
	response, err := ReadWithTimeout[model.AdsDeleteDeviceNotificationResponse](ctx, responseChannel, m.requestTimeout())
	if err != nil {
		return nil, errors.Wrap(err, "error writing")
	}
	return response, nil
}

// requestTimeout is how long to wait for the device to answer a request. It is set with the
// request-timeout-ms connection option; a connection built without parsed options gets the
// default.
func (m *Connection) requestTimeout() time.Duration {
	if m.configuration.RequestTimeout <= 0 {
		return adsModel.DefaultRequestTimeout
	}
	return m.configuration.RequestTimeout
}

// ReadWithTimeout waits for the answer to a request on ch, giving up after the given timeout.
//
// The answer is the response type T, or an AdsErrorResponse: an AMS router that cannot deliver a
// request - to a target net id or port it does not know - answers it with the request's invoke id
// and an AMS error code instead, and every answer with an AMS error code is parsed as one. That
// answer is returned as an error carrying the code. Anything else is reported as an error rather
// than trusted to be a T.
func ReadWithTimeout[T model.AmsPacket](ctx context.Context, ch <-chan model.AmsPacket, requestTimeout time.Duration) (T, error) {
	timeout, cancelFunc := utils.WithNamedTimeout(ctx, "read timeout", requestTimeout)
	defer cancelFunc()

	var zero T
	select {
	case answer := <-ch:
		if utils.IsNil(answer) {
			return zero, errors.New("channel closed")
		}
		if errorResponse, ok := answer.(model.AdsErrorResponse); ok {
			return zero, errors.Errorf("the request was answered with AMS error %s", errorResponse.GetErrorCode())
		}
		response, ok := answer.(T)
		if !ok {
			return zero, errors.Errorf("unexpected answer %T to the request", answer)
		}
		return response, nil
	case <-timeout.Done():
		return zero, errors.Errorf("timeout after %s", requestTimeout)
	}
}

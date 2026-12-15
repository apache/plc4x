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

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/ads/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/errors"
)

// Ping asks the device for its device info, the way plc4j's AdsTcpConnection.onPing does.
//
// The ping this connection inherited only looked at the connection's own state, so a session the
// device had stopped answering still passed: on TwinCAT 2, for one, a second TCP connection from the
// same source IP makes the device stop answering the first one while its socket stays open. The
// connection cache pings a connection when it is given back, and kept that one as a healthy one.
func (m *Connection) Ping(ctx context.Context) error {
	if err := m.DefaultConnection.Ping(ctx); err != nil {
		return err
	}
	response, err := m.ExecuteAdsReadDeviceInfoRequest(ctx)
	if err != nil {
		return errors.Wrap(err, "the device did not answer the ping")
	}
	if code := response.GetErrorCode(); code != readWriteModel.ReturnCode_OK {
		// The AMS router answered for the device: the session is up, but the target is not there.
		return errors.Errorf("the ping was answered with AMS error %s", code)
	}
	if result := response.GetResult(); result != readWriteModel.ReturnCode_OK {
		// The device answered, so it is reachable - which is all a ping asks, as in plc4j.
		m.log.Debug().Stringer("result", result).Msg("the device answered the ping with an error code")
	}
	return nil
}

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
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	model "github.com/apache/plc4x/plc4go/protocols/bacnetip/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/testutils"
)

// nakingDevice answers every segment of a segmented confirmed request with a negative SegmentAck
// that confirms segment 0 only, so the transfer never gets past segment 1.
type nakingDevice struct {
	conn     *net.UDPConn
	wg       sync.WaitGroup
	segments atomic.Int64
}

func startNakingDevice(t *testing.T) *nakingDevice {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 0})
	require.NoError(t, err)
	d := &nakingDevice{conn: conn}
	d.wg.Go(func() {
		buf := make([]byte, 4096)
		for {
			n, src, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			bvlc, err := model.BVLCParse[model.BVLC](t.Context(), append([]byte(nil), buf[:n]...))
			if err != nil {
				continue
			}
			npduRetriever, ok := bvlc.(interface{ GetNpdu() model.NPDU })
			if !ok {
				continue
			}
			request, ok := npduRetriever.GetNpdu().GetApdu().(model.APDUConfirmedRequest)
			if !ok || !request.GetSegmentedMessage() {
				continue
			}
			d.segments.Add(1)
			reply, err := wrapAPDU(model.NewAPDUSegmentAck(true, true, request.GetInvokeId(), 0, 1), false, nil).Serialize()
			if err != nil {
				continue
			}
			_, _ = conn.WriteToUDP(reply, src)
		}
	})
	t.Cleanup(func() {
		_ = conn.Close()
		d.wg.Wait()
	})
	return d
}

// A device that answers every segment of a request with a negative ack makes no progress. The
// sender retransmits a bounded number of times, as it does when acks do not come at all
// (ApduRetries), and then gives the request up; it does not retransmit for as long as the caller
// waits.
func TestSegmentedWrite_endlessNegativeAcksEndTheRequest(t *testing.T) {
	t.Skip("fails until the fix lands: segmentedRequestSender.send resets its retry count on every ack, negative ones included, so a device that only sends negative acks keeps the request retransmitting until the caller's deadline")
	log := testutils.ProduceTestingLogger(t)
	device := startNakingDevice(t)
	conn := newSegmentedTestConnection(t, log, device.conn.LocalAddr().(*net.UDPAddr).Port,
		"PeerMaxApduLengthAccepted=206&PeerSegmentationSupported=segmented-both")

	start := time.Now()
	_, err := executeLargeWrite(t, conn, 24)

	assert.Error(t, err)
	assert.Less(t, time.Since(start), 10*time.Second, "the request ran until the caller's deadline")
	assert.Less(t, device.segments.Load(), int64(50), "segments retransmitted for one request")
}

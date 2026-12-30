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

package modbus

import (
	"context"
	"net"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/modbus/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/options"
	"github.com/apache/plc4x/plc4go/spi/transports/tcp"
)

// These tests run the codecs over the real TCP transport on a loopback connection rather than over
// the test transport: the test transport moves bytes into its buffer whenever more are asked for
// than it holds, the TCP transport only reads the socket when its buffered reader runs out.

// connectLoopbackTcp connects a TCP transport instance to a listener on the loopback interface and
// hands back the instance together with the peer's end of the connection.
func connectLoopbackTcp(t *testing.T) (*tcp.TransportInstance, net.Conn) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	accepted := make(chan net.Conn, 1)
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			accepted <- conn
		}
	}()
	transportInstance := tcp.NewTcpTransportInstance(listener.Addr().(*net.TCPAddr), 1000, nil,
		options.WithCustomLogger(zerolog.Nop()))
	require.NoError(t, transportInstance.Connect(t.Context()))
	t.Cleanup(func() { _ = transportInstance.Close() })
	select {
	case peer := <-accepted:
		t.Cleanup(func() { _ = peer.Close() })
		return transportInstance, peer
	case <-time.After(5 * time.Second):
		t.Fatal("the loopback listener accepted no connection")
		return nil, nil
	}
}

// A device (or a gateway, or the network) delivers one response in two TCP segments. The first
// piece is long enough for the codec to stop filling, too short to be a frame; the codec has to
// read on and deliver the frame once the second piece is there. It returned "not enough data yet"
// for good instead: the buffered reader only reads the socket when it holds fewer bytes than asked
// for, and the codec never asks for more than it already holds. Every request after it times out.
func TestMessageCodecs_deliverAFrameThatArrivesInTwoPieces(t *testing.T) {
	t.Skip("fails until the fix lands: a frame that arrives in two pieces is never read beyond the first piece")
	pdu := readWriteModel.NewModbusPDUReadHoldingRegistersResponse([]byte{0x00, 0x2A, 0x00, 0x2B})
	tcpFrame, err := readWriteModel.NewModbusTcpADU(7, 1, pdu).Serialize()
	require.NoError(t, err)

	tests := []struct {
		name     string
		frame    []byte
		split    int
		newCodec func(*tcp.TransportInstance) spi.MessageCodec
	}{
		{
			name:  "tcp",
			frame: tcpFrame,
			split: 8, // MBAP header, unit and function code
			newCodec: func(transportInstance *tcp.TransportInstance) spi.MessageCodec {
				return NewMessageCodec(transportInstance, options.WithCustomLogger(zerolog.Nop()))
			},
		},
		{
			name:  "rtu over tcp",
			frame: rtuFrame(t, 1, pdu),
			split: 6,
			newCodec: func(transportInstance *tcp.TransportInstance) spi.MessageCodec {
				return NewMessageCodecRtu(transportInstance, options.WithCustomLogger(zerolog.Nop()))
			},
		},
		{
			name:  "ascii over tcp",
			frame: asciiFrame(t, 1, pdu),
			split: 12,
			newCodec: func(transportInstance *tcp.TransportInstance) spi.MessageCodec {
				return NewMessageCodecAscii(transportInstance, options.WithCustomLogger(zerolog.Nop()))
			},
		},
	}
	for _, testCase := range tests {
		t.Run(testCase.name, func(t *testing.T) {
			transportInstance, peer := connectLoopbackTcp(t)
			codec := testCase.newCodec(transportInstance)

			_, err := peer.Write(testCase.frame[:testCase.split])
			require.NoError(t, err)
			// The first piece is in the transport's buffer before the rest is sent.
			firstPieceBuffered := false
			for deadline := time.Now().Add(5 * time.Second); !firstPieceBuffered && time.Now().Before(deadline); {
				message, err := receiveOnce(t, codec)
				require.NoError(t, err)
				require.Nil(t, message, "half a frame is not a message")
				available, err := transportInstance.GetNumBytesAvailableInBuffer()
				firstPieceBuffered = err == nil && available == uint32(testCase.split)
			}
			require.True(t, firstPieceBuffered, "the first piece never reached the transport's buffer")

			_, err = peer.Write(testCase.frame[testCase.split:])
			require.NoError(t, err)

			var message spi.Message
			deadline := time.Now().Add(3 * time.Second)
			for message == nil && time.Now().Before(deadline) {
				message, err = receiveOnce(t, codec)
				require.NoError(t, err)
			}
			require.NotNil(t, message, "the frame was not delivered after its second piece arrived")
			adu, ok := message.(aduWithPdu)
			require.True(t, ok, "got %T", message)
			assert.Equal(t, pdu, adu.GetPdu())
		})
	}
}

// receiveOnce runs one Receive the way the codec's receive worker does, bounded by a short context.
func receiveOnce(t *testing.T, codec spi.MessageCodec) (spi.Message, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	return codec.(interface {
		Receive(context.Context) (spi.Message, error)
	}).Receive(ctx)
}

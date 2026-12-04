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

package s7

import (
	"bytes"
	"fmt"
	"testing"

	readWriteModel "github.com/apache/plc4x/plc4go/protocols/s7/readwrite/model"
)

func TestClass0DataTPKTUsesZeroSequenceNumber(t *testing.T) {
	for _, s7Reference := range []uint16{0, 1, 10, 0xffff} {
		t.Run(fmt.Sprintf("S7Ref%d", s7Reference), func(t *testing.T) {
			message := readWriteModel.NewS7MessageRequest(
				s7Reference,
				readWriteModel.NewS7ParameterSetupCommunication(1, 1, 240),
				nil,
			)
			packet := newClass0DataTPKT(message)
			data, ok := packet.GetPayload().(readWriteModel.COTPPacketData)
			if !ok {
				t.Fatalf("expected COTPPacketData, got %T", packet.GetPayload())
			}
			if !data.GetEot() || data.GetTpduRef() != 0 {
				t.Fatalf("expected EOT=true and COTP TPDU number 0, got EOT=%t and number=%d", data.GetEot(), data.GetTpduRef())
			}
			if got := data.GetPayload().GetTpduReference(); got != s7Reference {
				t.Fatalf("S7 PDU reference changed: got %d, want %d", got, s7Reference)
			}
			wire, err := packet.Serialize()
			if err != nil {
				t.Fatal(err)
			}
			if len(wire) < 7 || !bytes.Equal(wire[4:7], []byte{0x02, 0xF0, 0x80}) {
				t.Fatalf("expected COTP Data header 02 F0 80, got %x", wire)
			}
		})
	}
}

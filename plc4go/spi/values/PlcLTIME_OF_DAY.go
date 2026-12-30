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

package values

import (
	"context"
	"encoding/binary"
	"fmt"
	"time"

	apiValues "github.com/apache/plc4x/plc4go/pkg/api/values"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

type PlcLTIME_OF_DAY struct {
	PlcSimpleValueAdapter
	value time.Time
}

func NewPlcLTIME_OF_DAY(value any) PlcLTIME_OF_DAY {
	var safeValue time.Time
	switch value.(type) {
	case time.Time:
		castedValue := value.(time.Time)
		safeValue = time.Date(0, 0, 0, castedValue.Hour(), castedValue.Minute(), castedValue.Second(),
			castedValue.Nanosecond(), castedValue.Location())
	case uint64:
		// Interpreted as nanoseconds since midnight. The offset carries no timezone,
		// so the components are derived arithmetically in UTC instead of resolving in
		// the host's local zone.
		castedValue := value.(uint64)
		seconds := castedValue / 1_000_000_000
		nanoseconds := castedValue % 1_000_000_000
		safeValue = time.Date(0, 0, 0, int(seconds/3600), int(seconds%3600/60),
			int(seconds%60), int(nanoseconds), time.UTC)
	}

	return PlcLTIME_OF_DAY{
		value: safeValue,
	}
}

func NewPlcLTIME_OF_DAYFromNanosecondsSinceMidnight(nanosecondsSinceMidnight uint64) PlcLTIME_OF_DAY {
	return NewPlcLTIME_OF_DAY(nanosecondsSinceMidnight)
}

func (m PlcLTIME_OF_DAY) IsRaw() bool {
	return true
}

func (m PlcLTIME_OF_DAY) GetRaw() []byte {
	theBytes, _ := m.Serialize()
	return theBytes
}

func (m PlcLTIME_OF_DAY) GetNanosecondsSinceMidnight() uint64 {
	return uint64(m.value.Hour())*uint64(time.Hour) +
		uint64(m.value.Minute())*uint64(time.Minute) +
		uint64(m.value.Second())*uint64(time.Second) +
		uint64(m.value.Nanosecond())
}

func (m PlcLTIME_OF_DAY) IsTime() bool {
	return true
}

func (m PlcLTIME_OF_DAY) GetTime() time.Time {
	return m.value
}

func (m PlcLTIME_OF_DAY) GetString() string {
	return m.value.Format("15:04:05.000")
}

func (m PlcLTIME_OF_DAY) GetPlcValueType() apiValues.PlcValueType {
	return apiValues.LTIME_OF_DAY
}

func (m PlcLTIME_OF_DAY) Serialize() ([]byte, error) {
	wb := utils.NewWriteBufferByteBased(utils.WithByteOrderForByteBasedBuffer(binary.BigEndian))
	if err := m.SerializeWithWriteBuffer(context.Background(), wb); err != nil {
		return nil, err
	}
	return wb.GetBytes(), nil
}

func (m PlcLTIME_OF_DAY) SerializeWithWriteBuffer(ctx context.Context, writeBuffer utils.WriteBuffer) error {
	return writeBuffer.WriteString("PlcLTIME_OF_DAY", uint32(len([]rune(m.GetString()))*8), m.GetString(), utils.WithEncoding("UTF-8"))
}

func (m PlcLTIME_OF_DAY) String() string {
	return fmt.Sprintf("%s(%dbit):%v", m.GetPlcValueType(), uint32(len([]rune(m.GetString()))*8), m.value)
}

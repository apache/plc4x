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

type PlcLDATE_AND_TIME struct {
	PlcValueAdapter
	value time.Time
}

func NewPlcLDATE_AND_TIME(value any) PlcLDATE_AND_TIME {
	var timeValue time.Time
	switch value.(type) {
	case time.Time:
		timeValue = value.(time.Time)
	case uint64:
		castedValue := value.(uint64)
		seconds := castedValue / 1_000_000_000
		nanoseconds := castedValue % 1_000_000_000
		timeValue = time.Unix(int64(seconds), int64(nanoseconds)).UTC()
	}
	return PlcLDATE_AND_TIME{
		value: timeValue,
	}
}

func NewPlcLDATE_AND_TIMEFromNanosecondsSinceEpoch(nanosecondsSinceEpoch uint64) PlcLDATE_AND_TIME {
	return NewPlcLDATE_AND_TIME(nanosecondsSinceEpoch)
}

func (m PlcLDATE_AND_TIME) IsRaw() bool {
	return true
}

func (m PlcLDATE_AND_TIME) GetRaw() []byte {
	theBytes, _ := m.Serialize()
	return theBytes
}

func (m PlcLDATE_AND_TIME) GetNanosecondsSinceEpoch() uint64 {
	return uint64(m.value.UnixNano())
}

func (m PlcLDATE_AND_TIME) IsDate() bool {
	return true
}

func (m PlcLDATE_AND_TIME) GetDate() time.Time {
	return time.Date(m.value.Year(), m.value.Month(), m.value.Day(), 0, 0, 0, 0, time.UTC)
}

func (m PlcLDATE_AND_TIME) GetString() string {
	return m.GetDate().Format("2006-01-02")
}

func (m PlcLDATE_AND_TIME) IsDateTime() bool {
	return true
}

func (m PlcLDATE_AND_TIME) GetDateTime() time.Time {
	return m.value
}

func (m PlcLDATE_AND_TIME) GetPlcValueType() apiValues.PlcValueType {
	return apiValues.LDATE_AND_TIME
}

func (m PlcLDATE_AND_TIME) Serialize() ([]byte, error) {
	wb := utils.NewWriteBufferByteBased(utils.WithByteOrderForByteBasedBuffer(binary.BigEndian))
	if err := m.SerializeWithWriteBuffer(context.Background(), wb); err != nil {
		return nil, err
	}
	return wb.GetBytes(), nil
}

func (m PlcLDATE_AND_TIME) SerializeWithWriteBuffer(ctx context.Context, writeBuffer utils.WriteBuffer) error {
	return writeBuffer.WriteString("PlcLDATE_AND_TIME", uint32(len([]rune(m.GetString()))*8), m.GetString(), utils.WithEncoding("UTF-8"))
}

func (m PlcLDATE_AND_TIME) String() string {
	return fmt.Sprintf("%s(%dbit):%v", m.GetPlcValueType(), uint32(len([]rune(m.GetString()))*8), m.value)
}

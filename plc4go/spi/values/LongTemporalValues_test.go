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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	apiValues "github.com/apache/plc4x/plc4go/pkg/api/values"
)

// The generated S7 and ADS DataItem parsers build the 64-bit date and time values from the nanosecond counts the
// device sends (protocols/s7/readwrite/model/DataItem.go: LTIME_OF_DAY, DATE_AND_LTIME; protocols/ads/readwrite/
// model/DataItem.go: LDATE, LTIME_OF_DAY, LDATE_AND_TIME). The constructors they call lose the value: the read
// reports OK with a different date or time than the device sent.
func TestLongTemporalValues_keepTheNanosecondsTheDeviceSent(t *testing.T) {
	t.Skip("fails until the fix lands: the 64-bit date and time constructors drop or misread the nanosecond count")
	instant := time.Date(2024, time.May, 6, 7, 8, 9, 123456789, time.UTC)
	nanosecondsSinceEpoch := uint64(instant.UnixNano())
	nanosecondsSinceMidnight := uint64(7*time.Hour + 8*time.Minute + 9*time.Second + 123456789*time.Nanosecond)

	t.Run("DATE_AND_LTIME", func(t *testing.T) {
		// NewPlcDATA_AND_LTIMEFromNanosecondsSinceEpoch discards the result of time.Time.Add.
		value := NewPlcDATA_AND_LTIMEFromNanosecondsSinceEpoch(nanosecondsSinceEpoch)
		assert.True(t, value.GetDateTime().Equal(instant), "got %s", value.GetDateTime())
	})
	t.Run("LDATE", func(t *testing.T) {
		// NewPlcLDATEFromNanosecondsSinceEpoch hands a uint64 to NewPlcDATE, which knows time.Time and uint32 only.
		value := NewPlcLDATEFromNanosecondsSinceEpoch(nanosecondsSinceEpoch)
		date := value.GetDate()
		assert.Equal(t, []int{2024, 5, 6}, []int{date.Year(), int(date.Month()), date.Day()}, "got %s", date)
	})
	t.Run("LTIME_OF_DAY", func(t *testing.T) {
		// Divides by 1e6 instead of 1e9 and resolves the count in the local time zone.
		value := NewPlcLTIME_OF_DAYFromNanosecondsSinceMidnight(nanosecondsSinceMidnight)
		assert.Equal(t, nanosecondsSinceMidnight, value.GetNanosecondsSinceMidnight())
		got := value.GetTime()
		assert.Equal(t, []int{7, 8, 9, 123456789}, []int{got.Hour(), got.Minute(), got.Second(), got.Nanosecond()}, "got %s", got)
	})
	t.Run("LDATE_AND_TIME", func(t *testing.T) {
		// Divides by 1e6 instead of 1e9, drops the time of day and reports the type DATE.
		value := NewPlcLDATE_AND_TIMEFromNanosecondsSinceEpoch(nanosecondsSinceEpoch)
		assert.Equal(t, nanosecondsSinceEpoch, value.GetNanosecondsSinceEpoch())
		assert.Equal(t, apiValues.LDATE_AND_TIME, value.GetPlcValueType())
	})
}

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

#include <plc4c/spi/read_buffer.h>
#include <plc4c/spi/write_buffer.h>
#include <ctype.h>
#include <stdbool.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

#include "data_transport_size.h"

/*
 *
 *   Static functions
 *
 */
uint8_t plc4c_spi_evaluation_helper_str_len(char* str) {
  return strlen(str);
}

uint16_t plc4c_s7_read_write_event_item_length(plc4c_spi_read_buffer* io, uint16_t valueLength) {
  return 0;
}

uint16_t plc4c_s7_read_write_right_shift3(plc4c_spi_read_buffer* io, plc4c_s7_read_write_data_transport_size transportSize) {
  return 0;
}

plc4c_return_code plc4c_s7_read_write_left_shift3(plc4c_spi_write_buffer* io, uint16_t value) {
  return OK;
}

uint8_t plc4c_s7_read_write_bcd_to_int(plc4c_spi_read_buffer* io) {
  return 0;
}

uint16_t plc4c_s7_read_write_s7msec_to_int(plc4c_spi_read_buffer* io) {
  return 0;
}

// The encodings the mspec names for STRING ("UTF8") and WSTRING ("UTF16BE"), compared as plc4go
// does (case ignored); the spellings with a dash are accepted as well.
static bool plc4c_s7_read_write_encoding_is(const char* encoding, const char* name) {
  if (encoding == NULL) {
    return false;
  }
  for (; (*encoding != '\0') && (*name != '\0'); encoding++, name++) {
    if (tolower((unsigned char) *encoding) != tolower((unsigned char) *name)) {
      return false;
    }
  }
  return (*encoding == '\0') && (*name == '\0');
}

static bool plc4c_s7_read_write_is_utf8(const char* encoding) {
  return plc4c_s7_read_write_encoding_is(encoding, "UTF8") ||
         plc4c_s7_read_write_encoding_is(encoding, "UTF-8");
}

static bool plc4c_s7_read_write_is_utf16(const char* encoding) {
  return plc4c_s7_read_write_encoding_is(encoding, "UTF16") ||
         plc4c_s7_read_write_encoding_is(encoding, "UTF16BE") ||
         plc4c_s7_read_write_encoding_is(encoding, "UTF-16") ||
         plc4c_s7_read_write_encoding_is(encoding, "UTF-16BE");
}

// Appends one code point as UTF-8 and returns the position after it (at most 4 bytes).
static char* plc4c_s7_read_write_append_utf8(char* out, uint32_t code_point) {
  if (code_point < 0x80) {
    *out++ = (char) code_point;
  } else if (code_point < 0x800) {
    *out++ = (char) (0xC0 | (code_point >> 6));
    *out++ = (char) (0x80 | (code_point & 0x3F));
  } else if (code_point < 0x10000) {
    *out++ = (char) (0xE0 | (code_point >> 12));
    *out++ = (char) (0x80 | ((code_point >> 6) & 0x3F));
    *out++ = (char) (0x80 | (code_point & 0x3F));
  } else {
    *out++ = (char) (0xF0 | (code_point >> 18));
    *out++ = (char) (0x80 | ((code_point >> 12) & 0x3F));
    *out++ = (char) (0x80 | ((code_point >> 6) & 0x3F));
    *out++ = (char) (0x80 | (code_point & 0x3F));
  }
  return out;
}

#define PLC4C_S7_REPLACEMENT_CHARACTER 0xFFFD

/*
 * An S7 STRING is [max length: 1 byte][current length: 1 byte][the characters, padded up to the
 * declared length], a WSTRING the same with 2-byte lengths and UTF-16BE characters. As in plc4go,
 * up to stringLength characters are read (as many as the data holds), the first "current length"
 * of them make the value, and the padding after them may be missing. A value whose characters end
 * before min(current length, stringLength) is cut short: NULL, as for a missing length byte or an
 * unknown encoding. A WSTRING comes back as UTF-8, an unpaired surrogate as U+FFFD.
 * The caller frees what it gets (plc4c_data_destroy).
 */
char* plc4c_s7_read_write_parse_s7_string(plc4c_spi_read_buffer* io,
                                          int32_t stringLength,
                                          char* encoding) {
  if (stringLength < 0) {
    stringLength = 0;
  }
  if (plc4c_s7_read_write_is_utf8(encoding)) {
    // The max length is not needed: stringLength bounds what is read.
    uint8_t maxLength;
    if (plc4c_spi_read_unsigned_byte(io, 8, &maxLength) != OK) {
      return NULL;
    }
    uint8_t currentLength;
    if (plc4c_spi_read_unsigned_byte(io, 8, &currentLength) != OK) {
      return NULL;
    }
    int32_t expected = (currentLength < stringLength) ? currentLength : stringLength;
    char* result = malloc((size_t) expected + 1);
    if (result == NULL) {
      return NULL;
    }
    int32_t count = 0;
    for (int32_t i = 0; (i < stringLength) && plc4c_spi_read_has_more(io, 8); i++) {
      uint8_t val;
      if (plc4c_spi_read_unsigned_byte(io, 8, &val) != OK) {
        free(result);
        return NULL;
      }
      if (i < expected) {
        result[count++] = (char) val;
      }
    }
    if (count < expected) {
      free(result);
      return NULL;
    }
    result[count] = '\0';
    return result;
  }
  if (plc4c_s7_read_write_is_utf16(encoding)) {
    uint16_t maxLength;
    if (plc4c_spi_read_unsigned_short(io, 16, &maxLength) != OK) {
      return NULL;
    }
    uint16_t currentLength;
    if (plc4c_spi_read_unsigned_short(io, 16, &currentLength) != OK) {
      return NULL;
    }
    int32_t expected = (currentLength < stringLength) ? currentLength : stringLength;
    // A UTF-16 code unit takes at most 3 bytes in UTF-8, a surrogate pair 4 for its two units.
    char* result = malloc(((size_t) expected * 3) + 1);
    if (result == NULL) {
      return NULL;
    }
    char* out = result;
    uint16_t pendingHighSurrogate = 0;
    int32_t count = 0;
    for (int32_t i = 0; (i < stringLength) && plc4c_spi_read_has_more(io, 16); i++) {
      uint16_t unit;
      if (plc4c_spi_read_unsigned_short(io, 16, &unit) != OK) {
        free(result);
        return NULL;
      }
      if (i >= expected) {
        continue;
      }
      count++;
      bool isHigh = (unit >= 0xD800) && (unit <= 0xDBFF);
      bool isLow = (unit >= 0xDC00) && (unit <= 0xDFFF);
      if (pendingHighSurrogate != 0) {
        if (isLow) {
          uint32_t codePoint = 0x10000 + (((uint32_t) (pendingHighSurrogate - 0xD800)) << 10) + (unit - 0xDC00);
          out = plc4c_s7_read_write_append_utf8(out, codePoint);
          pendingHighSurrogate = 0;
          continue;
        }
        out = plc4c_s7_read_write_append_utf8(out, PLC4C_S7_REPLACEMENT_CHARACTER);
        pendingHighSurrogate = 0;
      }
      if (isHigh) {
        pendingHighSurrogate = unit;
      } else if (isLow) {
        out = plc4c_s7_read_write_append_utf8(out, PLC4C_S7_REPLACEMENT_CHARACTER);
      } else {
        out = plc4c_s7_read_write_append_utf8(out, unit);
      }
    }
    if (pendingHighSurrogate != 0) {
      out = plc4c_s7_read_write_append_utf8(out, PLC4C_S7_REPLACEMENT_CHARACTER);
    }
    if (count < expected) {
      free(result);
      return NULL;
    }
    *out = '\0';
    return result;
  }
  return NULL;
}

// Decodes the UTF-8 sequence at *in (at most end - *in bytes) and moves *in past it. Invalid
// bytes count one each and give U+FFFD, as Go's []rune(string) does.
static uint32_t plc4c_s7_read_write_next_code_point(const uint8_t** in, const uint8_t* end) {
  const uint8_t* cur = *in;
  uint8_t first = cur[0];
  size_t length;
  uint32_t codePoint;
  uint32_t minimum;
  if (first < 0x80) {
    *in = cur + 1;
    return first;
  } else if ((first & 0xE0) == 0xC0) {
    length = 2; codePoint = first & 0x1F; minimum = 0x80;
  } else if ((first & 0xF0) == 0xE0) {
    length = 3; codePoint = first & 0x0F; minimum = 0x800;
  } else if ((first & 0xF8) == 0xF0) {
    length = 4; codePoint = first & 0x07; minimum = 0x10000;
  } else {
    *in = cur + 1;
    return PLC4C_S7_REPLACEMENT_CHARACTER;
  }
  if ((size_t) (end - cur) < length) {
    *in = cur + 1;
    return PLC4C_S7_REPLACEMENT_CHARACTER;
  }
  for (size_t i = 1; i < length; i++) {
    if ((cur[i] & 0xC0) != 0x80) {
      *in = cur + 1;
      return PLC4C_S7_REPLACEMENT_CHARACTER;
    }
    codePoint = (codePoint << 6) | (cur[i] & 0x3F);
  }
  if ((codePoint < minimum) || (codePoint > 0x10FFFF) ||
      ((codePoint >= 0xD800) && (codePoint <= 0xDFFF))) {
    *in = cur + 1;
    return PLC4C_S7_REPLACEMENT_CHARACTER;
  }
  *in = cur + length;
  return codePoint;
}

/*
 * Writes an S7 STRING or WSTRING as plc4go does: [max length][current length][max length
 * characters, zero padded], the max length being stringLength capped at 254 (STRING) or 16382
 * (WSTRING). A longer value is cut to the max length (bytes for STRING, UTF-16 units for WSTRING).
 * value is a NUL-terminated UTF-8 string.
 */
plc4c_return_code plc4c_s7_read_write_serialize_s7_string(plc4c_spi_write_buffer* io,
                                                          char* value,
                                                          int32_t stringLength,
                                                          char* encoding) {
  if (value == NULL) {
    return NULL_VALUE;
  }
  if (stringLength < 0) {
    stringLength = 0;
  }
  size_t valueLength = strlen(value);
  plc4c_return_code res;
  if (plc4c_s7_read_write_is_utf8(encoding)) {
    uint8_t maxLength = (uint8_t) ((stringLength < 254) ? stringLength : 254);
    uint8_t currentLength = (uint8_t) ((valueLength < maxLength) ? valueLength : maxLength);
    if ((res = plc4c_spi_write_unsigned_byte(io, 8, maxLength)) != OK) {
      return res;
    }
    if ((res = plc4c_spi_write_unsigned_byte(io, 8, currentLength)) != OK) {
      return res;
    }
    for (uint8_t i = 0; i < maxLength; i++) {
      uint8_t val = (i < currentLength) ? (uint8_t) value[i] : 0;
      if ((res = plc4c_spi_write_unsigned_byte(io, 8, val)) != OK) {
        return res;
      }
    }
    return OK;
  }
  if (plc4c_s7_read_write_is_utf16(encoding)) {
    uint16_t maxLength = (uint16_t) ((stringLength < 16382) ? stringLength : 16382);
    // Count the UTF-16 units of the value first: the current length is written before them.
    const uint8_t* in = (const uint8_t*) value;
    const uint8_t* end = in + valueLength;
    uint16_t currentLength = 0;
    while ((in < end) && (currentLength < maxLength)) {
      uint32_t codePoint = plc4c_s7_read_write_next_code_point(&in, end);
      // A pair that does not fit any more is cut after its first unit, as plc4go does.
      currentLength += (codePoint >= 0x10000) ? 2 : 1;
    }
    if (currentLength > maxLength) {
      currentLength = maxLength;
    }
    if ((res = plc4c_spi_write_unsigned_short(io, 16, maxLength)) != OK) {
      return res;
    }
    if ((res = plc4c_spi_write_unsigned_short(io, 16, currentLength)) != OK) {
      return res;
    }
    in = (const uint8_t*) value;
    uint16_t written = 0;
    while ((in < end) && (written < currentLength)) {
      uint32_t codePoint = plc4c_s7_read_write_next_code_point(&in, end);
      if (codePoint >= 0x10000) {
        codePoint -= 0x10000;
        if ((res = plc4c_spi_write_unsigned_short(io, 16, (uint16_t) (0xD800 + (codePoint >> 10)))) != OK) {
          return res;
        }
        written++;
        if (written < currentLength) {
          if ((res = plc4c_spi_write_unsigned_short(io, 16, (uint16_t) (0xDC00 + (codePoint & 0x3FF)))) != OK) {
            return res;
          }
          written++;
        }
      } else {
        if ((res = plc4c_spi_write_unsigned_short(io, 16, (uint16_t) codePoint)) != OK) {
          return res;
        }
        written++;
      }
    }
    for (; written < maxLength; written++) {
      if ((res = plc4c_spi_write_unsigned_short(io, 16, 0)) != OK) {
        return res;
      }
    }
    return OK;
  }
  return INVALID_ARGUMENT;
}

// As plc4go: one byte, whatever the encoding. NULL when there is none.
char* plc4c_s7_read_write_parse_s7_char(plc4c_spi_read_buffer* io,
                                        char* encoding) {
  (void) encoding;
  uint8_t val;
  if (plc4c_spi_read_unsigned_byte(io, 8, &val) != OK) {
    return NULL;
  }
  char* result = malloc(sizeof(char) * 2);
  if (result == NULL) {
    return NULL;
  }
  result[0] = (char) val;
  result[1] = '\0';
  return result;
}

time_t plc4c_s7_read_write_parse_tia_time(plc4c_spi_read_buffer* io) {
  // TODO: Implement ...
  return 0;
}

time_t plc4c_s7_read_write_parse_s5_time(plc4c_spi_read_buffer* io) {
  // TODO: Implement ...
  return 0;
}

time_t plc4c_s7_read_write_parse_tia_l_time(plc4c_spi_read_buffer* io) {
  // TODO: Implement ...
  return 0;
}

time_t plc4c_s7_read_write_parse_tia_date(plc4c_spi_read_buffer* io) {
  // TODO: Implement ...
  return 0;
}

time_t plc4c_s7_read_write_parse_tia_time_of_day(plc4c_spi_read_buffer* io) {
  // TODO: Implement ...
  return 0;
}

time_t plc4c_s7_read_write_parse_tia_date_time(plc4c_spi_read_buffer* io) {
  // TODO: Implement ...
  return 0;
}

plc4c_return_code plc4c_s7_read_write_byte_to_bcd(plc4c_spi_write_buffer* writeBuffer, uint8_t value) {
  // TODO: Implement ...
  return 0;
}

plc4c_return_code plc4c_s7_read_write_int_to_s7msec(plc4c_spi_write_buffer* writeBuffer, uint16_t value) {
  // TODO: Implement ...
  return 0;
}

uint8_t plc4c_s7_read_write_parse_siemens_year(plc4c_spi_read_buffer* io) {
  return 0;
}

uint8_t plc4c_s7_read_write_parse_siemens_day_of_week(plc4c_spi_read_buffer* io) {
  uint8_t dayOfWeek = 0;
  // The nibble is BCD encoded, but a single BCD digit is its own value.
  plc4c_return_code res = plc4c_spi_read_unsigned_byte(io, 4, &dayOfWeek);
  if (res != OK) {
    return 0;
  }
  if ((dayOfWeek < 1) || (dayOfWeek > 7)) {
    return 0;
  }
  // An S7 counts from Sunday, the ISO week ends with it.
  return (dayOfWeek == 1) ? 7 : (uint8_t) (dayOfWeek - 1);
}


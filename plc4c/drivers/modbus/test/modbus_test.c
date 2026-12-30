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
#include <unity.h>

#include <stdlib.h>

#include "plc4c/spi/read_buffer.h"
#include "modbus_pdu_read_file_record_response_item.h"
#include "modbus_pdu_write_file_record_request_item.h"
#include <plc4c/spi/types_private.h>
#include <plc4c/system.h>
#include <plc4c/transport_tcp.h>
#include "plc4c/driver_modbus.h"
#include "modbus_options.h"

static plc4c_return_code parse_write_file_record_request_item(
    uint8_t* data, uint32_t length,
    plc4c_modbus_read_write_modbus_pdu_write_file_record_request_item** item) {
  plc4c_spi_read_buffer* read_buffer;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_spi_read_buffer_create(data, length, &read_buffer));
  plc4c_return_code result = plc4c_modbus_read_write_modbus_pdu_write_file_record_request_item_parse(
      plc4x_spi_context_background(), read_buffer, item);
  free(read_buffer);
  return result;
}

static plc4c_return_code parse_read_file_record_response_item(
    uint8_t* data, uint32_t length,
    plc4c_modbus_read_write_modbus_pdu_read_file_record_response_item** item) {
  plc4c_spi_read_buffer* read_buffer;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_spi_read_buffer_create(data, length, &read_buffer));
  plc4c_return_code result = plc4c_modbus_read_write_modbus_pdu_read_file_record_response_item_parse(
      plc4x_spi_context_background(), read_buffer, item);
  free(read_buffer);
  return result;
}

void parse_a_count_array_that_fills_the_rest_of_the_buffer(void) {
  // Reference type 6, file 1, record 2, one record of two bytes.
  uint8_t data[] = {0x06, 0x00, 0x01, 0x00, 0x02, 0x00, 0x01, 0xAB, 0xCD};
  plc4c_modbus_read_write_modbus_pdu_write_file_record_request_item* item = NULL;
  TEST_ASSERT_EQUAL_INT(OK, parse_write_file_record_request_item(data, sizeof(data), &item));
  TEST_ASSERT_EQUAL_size_t(2, plc4c_utils_list_size(item->record_data));
}

void parse_refuses_a_count_above_65535(void) {
  // A record length of 0x8001 names 65538 bytes of record data. Kept in 16 bits that count
  // was 2, and the two bytes that follow were taken for the whole record.
  uint8_t data[] = {0x06, 0x00, 0x01, 0x00, 0x02, 0x80, 0x01, 0xAB, 0xCD};
  plc4c_modbus_read_write_modbus_pdu_write_file_record_request_item* item = NULL;
  TEST_ASSERT_EQUAL_INT(PARSE_ERROR, parse_write_file_record_request_item(data, sizeof(data), &item));
}

void parse_refuses_a_count_larger_than_the_buffer(void) {
  // Two records of two bytes are named, one is there.
  uint8_t data[] = {0x06, 0x00, 0x01, 0x00, 0x02, 0x00, 0x02, 0xAB, 0xCD};
  plc4c_modbus_read_write_modbus_pdu_write_file_record_request_item* item = NULL;
  TEST_ASSERT_EQUAL_INT(PARSE_ERROR, parse_write_file_record_request_item(data, sizeof(data), &item));
}

void parse_refuses_a_negative_count(void) {
  // The data length counts the reference type too, so a data length of 0 makes a count of -1.
  uint8_t data[] = {0x00, 0x06, 0xAB, 0xCD};
  plc4c_modbus_read_write_modbus_pdu_read_file_record_response_item* item = NULL;
  TEST_ASSERT_EQUAL_INT(PARSE_ERROR, parse_read_file_record_response_item(data, sizeof(data), &item));
}

void parse_an_empty_count_array(void) {
  uint8_t data[] = {0x01, 0x06};
  plc4c_modbus_read_write_modbus_pdu_read_file_record_response_item* item = NULL;
  TEST_ASSERT_EQUAL_INT(OK, parse_read_file_record_response_item(data, sizeof(data), &item));
  TEST_ASSERT_EQUAL_size_t(0, plc4c_utils_list_size(item->data));
}

// Connecting only configures the transport and queues the connect task: nothing is opened
// before the system loop runs, so the configured port can be read right after.
static uint16_t connect_and_get_tcp_port(char* connection_string) {
  plc4c_system* system = NULL;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_system_create(&system));
  TEST_ASSERT_EQUAL_INT(OK, plc4c_system_add_driver(system, plc4c_driver_modbus_create()));
  TEST_ASSERT_EQUAL_INT(OK, plc4c_system_add_transport(system, plc4c_transport_tcp_create()));
  plc4c_connection* connection = NULL;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_system_connect(system, connection_string, &connection));
  return ((plc4c_transport_tcp_config*) connection->transport_configuration)->port;
}

void connect_without_a_port_uses_the_modbus_tcp_default_port(void) {
  TEST_ASSERT_EQUAL_UINT16(502, connect_and_get_tcp_port("modbus-tcp://127.0.0.1"));
  TEST_ASSERT_EQUAL_UINT16(502, connect_and_get_tcp_port("modbus-tcp:tcp://127.0.0.1"));
  TEST_ASSERT_EQUAL_UINT16(1234, connect_and_get_tcp_port("modbus-tcp://127.0.0.1:1234"));
}

void tcp_transport_without_a_port_and_without_a_default_port_is_refused(void) {
  plc4c_transport* transport = plc4c_transport_tcp_create();
  char connect_information[] = "127.0.0.1";
  void* configuration = NULL;
  TEST_ASSERT_EQUAL_INT(INVALID_CONNECTION_STRING,
                        transport->configure(connect_information, 0, NULL, &configuration));
  TEST_ASSERT_NULL(configuration);
  free(transport);
}

void tcp_transport_without_a_host_is_refused(void) {
  plc4c_transport* transport = plc4c_transport_tcp_create();
  // Both name a port but no host: strtok_r skips the leading ':' and took "502" for the host.
  char only_a_colon[] = ":";
  char only_a_port[] = ":502";
  void* configuration = NULL;
  TEST_ASSERT_EQUAL_INT(INVALID_CONNECTION_STRING,
                        transport->configure(only_a_colon, 502, NULL, &configuration));
  TEST_ASSERT_EQUAL_INT(INVALID_CONNECTION_STRING,
                        transport->configure(only_a_port, 502, NULL, &configuration));
  TEST_ASSERT_NULL(configuration);
  free(transport);
}

// modbus_options.h is generated from modbus.options: when the specification changed and the header was not
// regenerated, the digests differ.
void the_generated_options_are_those_of_the_current_specification(void) {
#ifdef MODBUS_OPTIONS_SPEC_SHA256
  TEST_ASSERT_EQUAL_STRING(MODBUS_OPTIONS_SPEC_SHA256, PLC4C_MODBUS_OPTIONS_SHA256);
#else
  TEST_IGNORE_MESSAGE("modbus.options is not in this source tree");
#endif
}

void the_driver_has_the_declared_protocol_code_transport_and_port(void) {
  plc4c_driver* driver = plc4c_driver_modbus_create();
  TEST_ASSERT_EQUAL_STRING("modbus-tcp", driver->protocol_code);
  TEST_ASSERT_EQUAL_STRING(PLC4C_MODBUS_OPTIONS_MODBUS_TCP_DEFAULT_TRANSPORT, driver->default_transport_code);
  TEST_ASSERT_EQUAL_UINT16(PLC4C_MODBUS_OPTIONS_MODBUS_TCP_DEFAULT_PORT, driver->default_port);
  TEST_ASSERT_EQUAL_UINT16(PLC4C_MODBUS_OPTIONS_MODBUS_TCP_TRANSPORT_TCP_PORT, driver->default_port);
  free(driver);
}

void setUp(void) {}

void tearDown(void) {}

int main(void) {
  UNITY_BEGIN();

  RUN_TEST(parse_a_count_array_that_fills_the_rest_of_the_buffer);
  RUN_TEST(parse_refuses_a_count_above_65535);
  RUN_TEST(parse_refuses_a_count_larger_than_the_buffer);
  RUN_TEST(parse_refuses_a_negative_count);
  RUN_TEST(parse_an_empty_count_array);
  RUN_TEST(connect_without_a_port_uses_the_modbus_tcp_default_port);
  RUN_TEST(tcp_transport_without_a_port_and_without_a_default_port_is_refused);
  RUN_TEST(tcp_transport_without_a_host_is_refused);
  RUN_TEST(the_generated_options_are_those_of_the_current_specification);
  RUN_TEST(the_driver_has_the_declared_protocol_code_transport_and_port);

  return UNITY_END();
}

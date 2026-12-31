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

#include "plc4c/spi/read_buffer.h"
#include "tpkt_packet.h"
#include "stdio.h"
#include <stdlib.h>
#include <string.h>
#include <wchar.h>
#include <plc4c/spi/types_private.h>
#include <plc4c/system.h>
#include <plc4c/transport_tcp.h>
#include "plc4c/driver_s7.h"
#include "plc4c/driver_s7_encode_decode.h"
#include "plc4c/driver_s7_packets.h"
#include "plc4c/driver_s7_static.h"
#include "data_item.h"
#include "device_group.h"
#include "s7_options.h"

void parser_serializer_test_s7_read_write();

void s7_address_parser_test();

void internal_assert_arrays_equal(uint8_t* expected_array, uint8_t* actual_array, uint8_t num_bytes);

/*void internal_assert_arrays_equal(uint8_t* expected_array,
                                  plc4c_spi_write_buffer* write_buffer,
                                  uint8_t num_bytes) {
  for (int i = 0; i < num_bytes; i++) {
    uint8_t expected_value = *(expected_array + i);
    uint8_t actual_value = *(write_buffer->data + i);
    // Needed for debugging on remote machines: Output the entire arrays content.
    if(expected_value != actual_value) {
      printf("\n");
      for(int j = 0; j < num_bytes; j++) {
        bool different = *(expected_array + j) !=  *(write_buffer->data + j);
        if(different) {
            printf("\033[0;31m");
        }
        printf("E=%02X %s A=%02X | ", *(expected_array + j), ( different ? "!=" : "=="), *(write_buffer->data + j));
        if(different) {
            printf("\033[0m");
        }
      }
      printf("\n");
    }
    TEST_ASSERT_EQUAL_UINT8_MESSAGE(expected_value, actual_value, "Byte arrays differ");
  }
}*/

// The bound the generated parsers carry is only worth anything if they actually
// consult it, so this goes through a real one rather than the context alone.
void parse_refuses_a_context_already_at_the_bound(void) {
  uint8_t payload[] = {0x03, 0x00, 0x00, 0x16, 0x11, 0xE0, 0x00, 0x00,
                       0x00, 0x01, 0x00, 0xC1, 0x02, 0x01, 0x00, 0xC2,
                       0x02, 0x01, 0x02, 0xC0, 0x01, 0x0A};

  plc4c_spi_read_buffer* read_buffer;
  TEST_ASSERT_EQUAL_INT(
      OK, plc4c_spi_read_buffer_create(payload, sizeof(payload), &read_buffer));

  // Stand where a deeply nested type would stand, one level short of the bound.
  plc4x_spi_context ctx = plc4x_spi_context_background();
  for (uint16_t i = 0; i < plc4x_spi_context_get_max_depth(); i++) {
    TEST_ASSERT_EQUAL_INT(OK, plc4x_spi_context_enter_type(&ctx));
  }

  plc4c_s7_read_write_tpkt_packet* message = NULL;
  TEST_ASSERT_EQUAL_INT(
      PARSE_ERROR,
      plc4c_s7_read_write_tpkt_packet_parse(ctx, read_buffer, &message));

  // The same bytes read fine from a context that has room, so the refusal was
  // the depth and not the payload.
  plc4c_spi_read_buffer* second_buffer;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_spi_read_buffer_create(payload, sizeof(payload), &second_buffer));
  plc4c_s7_read_write_tpkt_packet* ok_message = NULL;
  TEST_ASSERT_EQUAL_INT(
      OK, plc4c_s7_read_write_tpkt_packet_parse(plc4x_spi_context_background(),
                                                second_buffer, &ok_message));
  free(read_buffer);
  free(second_buffer);
}

void internal_parse_serialize_test(uint8_t* payload,
                                   uint8_t payload_size) {
  // Create a new read_buffer instance
  plc4c_spi_read_buffer* read_buffer;
  plc4c_return_code return_code =
      plc4c_spi_read_buffer_create(payload, payload_size, &read_buffer);
  if (return_code != OK) {
    TEST_FAIL_MESSAGE("Error creating read buffer");
  }

  plc4c_s7_read_write_tpkt_packet* message = NULL;
  return_code = plc4c_s7_read_write_tpkt_packet_parse(plc4x_spi_context_background(), read_buffer, &message);
  if (return_code != OK) {
    TEST_FAIL_MESSAGE("Error parsing packet");
  }

  plc4c_spi_write_buffer* write_buffer;
  return_code = plc4c_spi_write_buffer_create(payload_size, &write_buffer);
  if (return_code != OK) {
    TEST_FAIL_MESSAGE("Error writing to buffer");
  }

  return_code =
      plc4c_s7_read_write_tpkt_packet_serialize(plc4x_spi_context_background(), write_buffer, message);

  if (return_code != OK) {
    TEST_FAIL_MESSAGE("Error serializing");
  }

  internal_assert_arrays_equal(payload, write_buffer->data, payload_size);

  printf("Success");
}

void parse_cotp_connection_request() {
  uint8_t payload[] = {0x03, 0x00, 0x00, 0x16, 0x11, 0xe0, 0x00, 0x00,
                       0x00, 0x0f, 0x00, 0xc2, 0x02, 0x01, 0x00, 0xc1,
                       0x02, 0x03, 0x11, 0xc0, 0x01, 0x0a};
  internal_parse_serialize_test(payload, sizeof(payload));
}

// Parses the COTP connection request above from a buffer in which it starts at the given
// offset, so its parameters (an array with a length) start past the first 255 bytes.
static plc4c_return_code parse_cotp_connection_request_at(uint16_t offset,
                                                         plc4c_s7_read_write_tpkt_packet** message) {
  uint8_t request[] = {0x03, 0x00, 0x00, 0x16, 0x11, 0xe0, 0x00, 0x00,
                       0x00, 0x0f, 0x00, 0xc2, 0x02, 0x01, 0x00, 0xc1,
                       0x02, 0x03, 0x11, 0xc0, 0x01, 0x0a};
  static uint8_t data[300 + sizeof(request)];
  memset(data, 0, sizeof(data));
  memcpy(data + offset, request, sizeof(request));

  plc4c_spi_read_buffer* read_buffer;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_spi_read_buffer_create(data, offset + sizeof(request), &read_buffer));
  for (uint16_t i = 0; i < offset; i++) {
    uint8_t ignored;
    TEST_ASSERT_EQUAL_INT(OK, plc4c_spi_read_unsigned_byte(read_buffer, 8, &ignored));
  }
  plc4c_return_code result =
      plc4c_s7_read_write_tpkt_packet_parse(plc4x_spi_context_background(), read_buffer, message);
  free(read_buffer);
  return result;
}

void parse_a_length_array_past_the_first_255_bytes(void) {
  plc4c_s7_read_write_tpkt_packet* message = NULL;
  TEST_ASSERT_EQUAL_INT(OK, parse_cotp_connection_request_at(300, &message));
  TEST_ASSERT_NOT_NULL(message->payload);
  TEST_ASSERT_EQUAL_size_t(3, plc4c_utils_list_size(message->payload->parameters));
}

void parse_refuses_a_length_array_longer_than_the_buffer(void) {
  // The COTP header length (0x11) names 17 bytes; only the first 12 are in the buffer.
  uint8_t payload[] = {0x03, 0x00, 0x00, 0x16, 0x11, 0xe0, 0x00, 0x00,
                       0x00, 0x0f, 0x00, 0xc2, 0x02, 0x01, 0x00, 0xc1};
  plc4c_spi_read_buffer* read_buffer;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_spi_read_buffer_create(payload, sizeof(payload), &read_buffer));
  plc4c_s7_read_write_tpkt_packet* message = NULL;
  TEST_ASSERT_EQUAL_INT(
      PARSE_ERROR, plc4c_s7_read_write_tpkt_packet_parse(plc4x_spi_context_background(), read_buffer, &message));
  free(read_buffer);
}

// The user-data payload items take their function group, type and subfunction from
// the parameter's first item: a parameter without items is a parse error, not a
// message whose payload is left out.
void parse_refuses_user_data_without_parameter_items(void) {
  uint8_t payload[] = {0x03, 0x00, 0x00, 0x17,  // TPKT, 23 bytes
                       0x02, 0xf0, 0x80,        // COTP data, last data unit
                       0x32, 0x07, 0x00, 0x00,  // S7 user data
                       0x00, 0x01,              // TPDU reference
                       0x00, 0x02,              // parameter length
                       0x00, 0x04,              // payload length
                       0x00, 0x00,              // user-data parameter, no items
                       0xff, 0x09, 0x00, 0x00}; // a payload item
  plc4c_spi_read_buffer* read_buffer;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_spi_read_buffer_create(payload, sizeof(payload), &read_buffer));
  plc4c_s7_read_write_tpkt_packet* message = NULL;
  TEST_ASSERT_EQUAL_INT(
      PARSE_ERROR, plc4c_s7_read_write_tpkt_packet_parse(plc4x_spi_context_background(), read_buffer, &message));
  free(read_buffer);
}

void parse_cotp_connection_response() {
  uint8_t payload[] = {0x03, 0x00, 0x00, 0x16, 0x11, 0xd0, 0x00, 0x0f,
                       0x00, 0x0b, 0x00, 0xc0, 0x01, 0x0a, 0xc1, 0x02,
                       0x03, 0x11, 0xc2, 0x02, 0x01, 0x00};
  internal_parse_serialize_test(payload, sizeof(payload));
}

void parse_s7_communication_setup_request() {
  uint8_t payload[] = {0x03, 0x00, 0x00, 0x19, 0x02, 0xf0, 0x81, 0x32, 0x01,
                       0x00, 0x00, 0x00, 0x00, 0x00, 0x08, 0x00, 0x00, 0xf0,
                       0x00, 0x00, 0x08, 0x00, 0x08, 0x03, 0xf0};
  internal_parse_serialize_test(payload, sizeof(payload));
}

void parse_s7_communication_setup_response() {
  uint8_t payload[] = {0x03, 0x00, 0x00, 0x1b, 0x02, 0xf0, 0x80, 0x32, 0x03,
                       0x00, 0x00, 0x00, 0x00, 0x00, 0x08, 0x00, 0x00, 0x00,
                       0x00, 0xf0, 0x00, 0x00, 0x03, 0x00, 0x03, 0x00, 0xf0};
  internal_parse_serialize_test(payload, sizeof(payload));
}

void parse_s7_read_plc_type_request() {
  uint8_t payload[] = {0x03, 0x00, 0x00, 0x21, 0x02, 0xf0, 0x82, 0x32, 0x07,
                       0x00, 0x00, 0x00, 0x01, 0x00, 0x08, 0x00, 0x08, 0x00,
                       0x01, 0x12, 0x04, 0x11, 0x44, 0x01, 0x00, 0xff, 0x09,
                       0x00, 0x04, 0x00, 0x11, 0x00, 0x00};
  internal_parse_serialize_test(payload, sizeof(payload));
}

void parse_s7_read_plc_type_response() {
  uint8_t payload[] = {
      0x03, /* protocolId */
      0x00,
      0x00, 0x7d, /* len */
        0x02, /* headerLength */
        0xf0, /* tpduCode */
          0x80, /* EOT & tpduRef */

        0x32, /* protocolId */
        0x07, /* messageType */
        0x00, 0x00,
        0x00, 0x01, /* tpduReference */
        0x00, 0x0c, /* parameterLength */
        0x00, 0x60, /* payloadLength */

        0x00, /* parameterType */
        0x01, /* numItems */
          0x12, /* itemType */
          0x08, /* itemLength */
          0x12, /* method */
          0x84, /* cpuFunctionType & cpuFunctionGroup */
          0x01, /* cpuSubfunction */
          0x01, /* sequenceNumber */
          0x00, /* dataUnitReferenceNumber */
          0x00, /* lastDataUnit */
          0x00, 0x00, /* errorCode */

        0xff, /* returnCode */
        0x09, /* transportSize */
        0x00, 0x5c, /* dataLength */
        0x00, 0x11, /* typeClass & sublistExtract & sublistList */
        0x00, 0x00, /* szlIndex */

          0x00, 0x1c, /* szlItemLength */
          0x00, 0x03, /* szlItemCount */

          0x00, 0x01, /* itemIndex */
          0x36, 0x45, 0x53, 0x37, 0x20, 0x32, 0x31, 0x32, 0x2d, 0x31, 0x42, 0x44, 0x33, 0x30, 0x2d, 0x30, 0x58, 0x42, 0x30, 0x20, /* mlfb */
          0x20, 0x20, /* moduleTypeId */
          0x00, 0x01, /* ausbg */
          0x20, 0x20, /* ausbe */

          0x00, 0x06, /* itemIndex */
          0x36, 0x45, 0x53, 0x37, 0x20, 0x32, 0x31, 0x32, 0x2d, 0x31, 0x42, 0x44, 0x33, 0x30, 0x2d, 0x30, 0x58, 0x42, 0x30, 0x20, /* mlfb */
          0x20, 0x20, /* moduleTypeId */
          0x00, 0x01, /* ausbg */
          0x20, 0x20, /* ausbe */

          0x00, 0x07, /* itemIndex */
          0x36, 0x45, 0x53, 0x37, 0x20, 0x32, 0x31, 0x32, 0x2d, 0x31, 0x42, 0x44, 0x33, 0x30, 0x2d, 0x30, 0x58, 0x42, 0x30, 0x20, /* mlfb */
          0x20, 0x20, /* moduleTypeId */
          0x56, 0x02, /* ausbg */
          0x00, 0x02}; /* ausbe */
  internal_parse_serialize_test(payload, sizeof(payload));
}

void parse_s7_read_request() {
  uint8_t payload[] = {
      0x03, 0x00, 0x00, 0x43, 0x02, 0xf0, 0x8b, 0x32, 0x01, 0x00, 0x00, 0x00,
      0x0b, 0x00, 0x32, 0x00, 0x00, 0x04, 0x04, 0x12, 0x0a, 0x10, 0x01, 0x00,
      0x01, 0x00, 0x00, 0x82, 0x00, 0x00, 0x00, 0x12, 0x0a, 0x10, 0x01, 0x00,
      0x01, 0x00, 0x00, 0x82, 0x00, 0x00, 0x00, 0x12, 0x0a, 0x10, 0x01, 0x00,
      0x01, 0x00, 0x00, 0x82, 0x00, 0x00, 0x00, 0x12, 0x0a, 0x10, 0x01, 0x00,
      0x01, 0x00, 0x00, 0x82, 0x00, 0x00, 0x00};
  internal_parse_serialize_test(payload, sizeof(payload));
}

void parse_s7_read_response() {
  uint8_t payload[] = {0x03, 0x00, 0x00, 0x2C, 0x02, 0xf0, 0x80, 0x32, 0x03,
                       0x00, 0x00, 0x00, 0x0b, 0x00, 0x02, 0x00, 0x17, 0x00,
                       0x00, 0x04, 0x04, 0xff, 0x03, 0x00, 0x01, 0x01, 0x00,
                       0xff, 0x03, 0x00, 0x01, 0x01, 0x00, 0xff, 0x03, 0x00,
                       0x01, 0x01, 0x00, 0xff, 0x03, 0x00, 0x01, 0x01};
  internal_parse_serialize_test(payload, sizeof(payload));
}

void parse_s7_read_error_response() {
  uint8_t payload[] = {0x03, 0x00, 0x00, 0x13, 0x02, 0xf0, 0x80,
                       0x32, 0x02, 0x00, 0x00, 0x00, 0x0a, 0x00,
                       0x00, 0x00, 0x00, 0x85, 0x00};
  internal_parse_serialize_test(payload, sizeof(payload));
}

void parse_s7_write_request() {
  uint8_t payload[] = {
      0x03, 0x00, 0x00, 0x5A, 0x02, 0xf0, 0x8e, 0x32, 0x01, 0x00, 0x00, 0x00,
      0x0e, 0x00, 0x32, 0x00, 0x17, 0x05, 0x04, 0x12, 0x0a, 0x10, 0x01, 0x00,
      0x01, 0x00, 0x00, 0x82, 0x00, 0x00, 0x00, 0x12, 0x0a, 0x10, 0x01, 0x00,
      0x01, 0x00, 0x00, 0x82, 0x00, 0x00, 0x01, 0x12, 0x0a, 0x10, 0x01, 0x00,
      0x01, 0x00, 0x00, 0x82, 0x00, 0x00, 0x02, 0x12, 0x0a, 0x10, 0x01, 0x00,
      0x01, 0x00, 0x00, 0x82, 0x00, 0x00, 0x03, 0xff, 0x03, 0x00, 0x01, 0x01,
      0x00, 0xff, 0x03, 0x00, 0x01, 0x01, 0x00, 0xff, 0x03, 0x00, 0x01, 0x01,
      0x00, 0xff, 0x03, 0x00, 0x01, 0x01};
  internal_parse_serialize_test(payload, sizeof(payload));
}

void parse_s7_write_response() {
  uint8_t payload[] = {0x03, 0x00, 0x00, 0x19, 0x02, 0xf0, 0x80, 0x32, 0x03,
                       0x00, 0x00, 0x00, 0x0e, 0x00, 0x02, 0x00, 0x04, 0x00,
                       0x00, 0x05, 0x04, 0xff, 0xff, 0xff, 0xff};
  internal_parse_serialize_test(payload, sizeof(payload));
}

// Connecting only configures the transport and queues the connect task: nothing is opened
// before the system loop runs, so the configured port can be read right after.
static uint16_t connect_and_get_tcp_port(char* connection_string) {
  plc4c_system* system = NULL;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_system_create(&system));
  TEST_ASSERT_EQUAL_INT(OK, plc4c_system_add_driver(system, plc4c_driver_s7_create()));
  TEST_ASSERT_EQUAL_INT(OK, plc4c_system_add_transport(system, plc4c_transport_tcp_create()));
  plc4c_connection* connection = NULL;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_system_connect(system, connection_string, &connection));
  return ((plc4c_transport_tcp_config*) connection->transport_configuration)->port;
}

void connect_without_a_port_uses_the_iso_on_tcp_port(void) {
  TEST_ASSERT_EQUAL_UINT16(102, connect_and_get_tcp_port("s7://127.0.0.1"));
  TEST_ASSERT_EQUAL_UINT16(102, connect_and_get_tcp_port("s7:tcp://127.0.0.1"));
  TEST_ASSERT_EQUAL_UINT16(1234, connect_and_get_tcp_port("s7://127.0.0.1:1234"));
}

// The configuration a connection string without options gives, prepared as the connect state machine does.
static plc4c_driver_s7_config* default_connection_configuration(void) {
  plc4c_driver* driver = plc4c_driver_s7_create();
  plc4c_driver_s7_config* configuration = NULL;
  TEST_ASSERT_EQUAL_INT(OK, driver->configure_function(NULL, (void**) &configuration));
  free(driver);
  plc4c_driver_s7_prepare_connection(configuration);
  return configuration;
}

static void assert_serializes_to(plc4c_s7_read_write_tpkt_packet* packet, uint8_t* expected, uint16_t expected_size) {
  uint16_t size = plc4c_s7_read_write_tpkt_packet_length_in_bytes(plc4x_spi_context_background(), packet);
  TEST_ASSERT_EQUAL_UINT16(expected_size, size);
  plc4c_spi_write_buffer* write_buffer;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_spi_write_buffer_create(size, &write_buffer));
  TEST_ASSERT_EQUAL_INT(OK, plc4c_s7_read_write_tpkt_packet_serialize(plc4x_spi_context_background(), write_buffer,
                                                                       packet));
  TEST_ASSERT_EQUAL_HEX8_ARRAY(expected, write_buffer->data, expected_size);
  free(write_buffer->data);
  free(write_buffer);
}

// A default connection asks, as plc4go does, for the COTP TPDU size that holds the PDU size of 1024 (1024 bytes)
// and for that size less 16 bytes as the S7 PDU length: 1008. It asked for 65530 before (the TPDU size code 0x0a
// less 16, wrapped around).
void a_default_connection_asks_for_the_pdu_length_plc4go_asks_for(void) {
  plc4c_driver_s7_config* configuration = default_connection_configuration();
  TEST_ASSERT_EQUAL_INT(plc4c_s7_read_write_cotp_tpdu_size_SIZE_1024, configuration->cotp_tpdu_size);
  TEST_ASSERT_EQUAL_UINT16(1008, configuration->pdu_size);

  plc4c_s7_read_write_tpkt_packet* packet = NULL;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_driver_s7_create_s7_connection_request(configuration, &packet));
  // Setup communication: max AMQ caller 8, max AMQ callee 8, PDU length 0x03f0.
  uint8_t expected[] = {0x03, 0x00, 0x00, 0x19, 0x02, 0xf0, 0x81, 0x32, 0x01,
                        0x00, 0x00, 0x00, 0x00, 0x00, 0x08, 0x00, 0x00, 0xf0,
                        0x00, 0x00, 0x08, 0x00, 0x08, 0x03, 0xf0};
  assert_serializes_to(packet, expected, sizeof(expected));
  plc4c_driver_s7_destroy_s7_connection_request(packet);
  free(configuration);
}

// The COTP connection request of a default connection: TPDU size 1024, calling TSAP 0x0311 (OTHERS, rack 1, slot 1),
// called TSAP 0x0100 (PG_OR_PC, rack 0, slot 0), the TSAPs plc4go and plc4j send.
void a_default_connection_sends_the_tsaps_of_the_default_rack_and_slot(void) {
  plc4c_driver_s7_config* configuration = default_connection_configuration();
  plc4c_s7_read_write_tpkt_packet* packet = NULL;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_driver_s7_create_cotp_connection_request(configuration, &packet));
  uint8_t expected[] = {0x03, 0x00, 0x00, 0x16, 0x11, 0xe0, 0x00, 0x00,
                        0x00, 0x0f, 0x00, 0xc2, 0x02, 0x01, 0x00, 0xc1,
                        0x02, 0x03, 0x11, 0xc0, 0x01, 0x0a};
  assert_serializes_to(packet, expected, sizeof(expected));
  plc4c_driver_s7_destroy_cotp_connection_request(packet);
  free(configuration);
}

// s7_options.h is generated from s7.options: when the specification changed and the header was not regenerated,
// the digests differ.
void the_generated_options_are_those_of_the_current_specification(void) {
#ifdef S7_OPTIONS_SPEC_SHA256
  TEST_ASSERT_EQUAL_STRING(S7_OPTIONS_SPEC_SHA256, PLC4C_S7_OPTIONS_SHA256);
#else
  TEST_IGNORE_MESSAGE("s7.options is not in this source tree");
#endif
}

void the_driver_has_the_declared_protocol_code_transport_and_port(void) {
  plc4c_driver* driver = plc4c_driver_s7_create();
  TEST_ASSERT_EQUAL_STRING("s7", driver->protocol_code);
  TEST_ASSERT_EQUAL_STRING("tcp", driver->default_transport_code);
  TEST_ASSERT_EQUAL_STRING(PLC4C_S7_OPTIONS_S7_DEFAULT_TRANSPORT, driver->default_transport_code);
  TEST_ASSERT_EQUAL_UINT16(PLC4C_S7_OPTIONS_S7_DEFAULT_PORT, driver->default_port);
  TEST_ASSERT_EQUAL_UINT16(PLC4C_S7_OPTIONS_S7_TRANSPORT_TCP_PORT, driver->default_port);
  free(driver);
}

// A connection string without options gives the defaults s7.options declares, with the values plc4go sends.
void a_connection_without_options_has_the_declared_defaults(void) {
  plc4c_driver* driver = plc4c_driver_s7_create();
  plc4c_driver_s7_config* configuration = NULL;
  TEST_ASSERT_EQUAL_INT(OK, driver->configure_function(NULL, (void**) &configuration));
  free(driver);
  TEST_ASSERT_EQUAL_UINT8(1, configuration->local_rack);
  TEST_ASSERT_EQUAL_UINT8(1, configuration->local_slot);
  TEST_ASSERT_EQUAL_INT(PLC4C_DRIVER_S7_DEVICE_GROUP_OTHERS, configuration->local_device_group);
  TEST_ASSERT_EQUAL_UINT8(0, configuration->remote_rack);
  TEST_ASSERT_EQUAL_UINT8(0, configuration->remote_slot);
  TEST_ASSERT_EQUAL_INT(PLC4C_DRIVER_S7_DEVICE_GROUP_PG_OR_PC, configuration->remote_device_group);
  TEST_ASSERT_EQUAL_UINT16(1024, configuration->pdu_size);
  TEST_ASSERT_EQUAL_UINT8(8, configuration->max_amq_caller);
  TEST_ASSERT_EQUAL_UINT8(8, configuration->max_amq_callee);
  // The controller type is not taken from the header (the driver's enum is its own): ANY, as declared.
  TEST_ASSERT_EQUAL_STRING("ANY", PLC4C_S7_OPTIONS_S7_OPTION_CONTROLLER_TYPE_DEFAULT);
  TEST_ASSERT_EQUAL_INT(PLC4C_DRIVER_S7_CONTROLLER_TYPE_ANY, configuration->controller_type);
  free(configuration);
}

// The device groups are the values s7.mspec's DeviceGroup gives the same names, as plc4go maps them.
void the_device_groups_have_the_values_of_the_mspec(void) {
  TEST_ASSERT_EQUAL_INT(PLC4C_DRIVER_S7_DEVICE_GROUP_PG_OR_PC, plc4c_s7_read_write_device_group_value_of("PG_OR_PC"));
  TEST_ASSERT_EQUAL_INT(PLC4C_DRIVER_S7_DEVICE_GROUP_OS, plc4c_s7_read_write_device_group_value_of("OS"));
  TEST_ASSERT_EQUAL_INT(PLC4C_DRIVER_S7_DEVICE_GROUP_OTHERS, plc4c_s7_read_write_device_group_value_of("OTHERS"));
}

// The TSAPs come from the device groups in the configuration (the defaults give 0x0311 and 0x0100, checked above).
void the_tsaps_come_from_the_configured_device_groups(void) {
  plc4c_driver_s7_config* configuration = default_connection_configuration();
  configuration->local_device_group = PLC4C_DRIVER_S7_DEVICE_GROUP_PG_OR_PC;
  configuration->remote_device_group = PLC4C_DRIVER_S7_DEVICE_GROUP_OS;
  configuration->pdu_size = 1024;
  plc4c_driver_s7_prepare_connection(configuration);
  TEST_ASSERT_EQUAL_HEX16(0x0111, configuration->calling_tsap_id);
  TEST_ASSERT_EQUAL_HEX16(0x0200, configuration->called_tsap_id);
  free(configuration);
}

// A STRING or WSTRING value is released with plc4c_data_destroy, which frees the string: the
// value the S7 string helper hands back has to be one that can be freed.
static void parse_and_release_a_string(char* data_protocol_id) {
  uint8_t payload[] = {0x00, 0x04, 0x00, 0x02, 0x00, 'h', 0x00, 'i', 0x00, 0x00, 0x00, 0x00};
  plc4c_spi_read_buffer* read_buffer;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_spi_read_buffer_create(payload, sizeof(payload), &read_buffer));
  plc4c_data* value = NULL;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_s7_read_write_data_item_parse(
      plc4x_spi_context_background(), read_buffer, data_protocol_id,
      plc4c_s7_read_write_controller_type_ANY, 4, &value));
  TEST_ASSERT_NOT_NULL(value);
  TEST_ASSERT_NOT_NULL(value->data.string_value);
  plc4c_data_destroy(value);
  plc4c_spi_read_buffer_destroy(read_buffer);
}

void a_parsed_string_can_be_released(void) {
  parse_and_release_a_string("IEC61131_STRING");
}

void a_parsed_wstring_can_be_released(void) {
  parse_and_release_a_string("IEC61131_WSTRING");
}

// A string whose bytes end before its declared length is refused. The buffer the helper took
// for it is released (the leak this checks for shows in a build with -fsanitize=address).
void parse_s7_string_refuses_a_string_shorter_than_its_length(void) {
  uint8_t payload[] = {0x0a, 0x05, 'a', 'b'};
  plc4c_spi_read_buffer* read_buffer;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_spi_read_buffer_create(payload, sizeof(payload), &read_buffer));
  TEST_ASSERT_NULL(plc4c_s7_read_write_parse_s7_string(read_buffer, 10, "UTF8"));
  plc4c_spi_read_buffer_destroy(read_buffer);
}

// The same for a char with no byte left to read.
void parse_s7_char_refuses_an_empty_buffer(void) {
  uint8_t payload[] = {0x00};
  plc4c_spi_read_buffer* read_buffer;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_spi_read_buffer_create(payload, 0, &read_buffer));
  TEST_ASSERT_NULL(plc4c_s7_read_write_parse_s7_char(read_buffer, "UTF-8"));
  plc4c_spi_read_buffer_destroy(read_buffer);
}

plc4c_return_code plc4c_driver_s7_parse_read_response(plc4c_read_request_execution* execution,
                                                      plc4c_s7_read_write_tpkt_packet* packet);
void plc4c_driver_s7_free_read_response(plc4c_read_response* response);

// Parses an S7 string with the helper the generated data item parser calls; NULL if it refuses.
static char* parse_s7_string(uint8_t* payload, uint16_t length, int32_t string_length, char* encoding) {
  plc4c_spi_read_buffer* read_buffer;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_spi_read_buffer_create(payload, length, &read_buffer));
  char* value = plc4c_s7_read_write_parse_s7_string(read_buffer, string_length, encoding);
  plc4c_spi_read_buffer_destroy(read_buffer);
  return value;
}

static void assert_parses_s7_string(char* expected, uint8_t* payload, uint16_t length,
                                    int32_t string_length, char* encoding) {
  char* value = parse_s7_string(payload, length, string_length, encoding);
  TEST_ASSERT_NOT_NULL(value);
  TEST_ASSERT_EQUAL_STRING(expected, value);
  free(value);
}

// The names the mspec passes: "UTF8" for STRING, "UTF16BE" for WSTRING (these read as empty
// strings before).
void parse_s7_string_reads_a_string(void) {
  uint8_t payload[] = {0x0a, 0x05, 'h', 'e', 'l', 'l', 'o', 0x00, 0x00, 0x00, 0x00, 0x00};
  assert_parses_s7_string("hello", payload, sizeof(payload), 10, "UTF8");
}

void parse_s7_string_reads_an_empty_string(void) {
  uint8_t payload[] = {0x0a, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00};
  assert_parses_s7_string("", payload, sizeof(payload), 10, "UTF8");
}

void parse_s7_string_reads_a_string_of_its_maximum_length(void) {
  uint8_t payload[] = {0x04, 0x04, 'a', 'b', 'c', 'd'};
  assert_parses_s7_string("abcd", payload, sizeof(payload), 4, "UTF8");
}

// As in plc4go, the padding after the characters may be missing.
void parse_s7_string_reads_a_string_without_its_padding(void) {
  uint8_t payload[] = {0x0a, 0x02, 'h', 'i'};
  assert_parses_s7_string("hi", payload, sizeof(payload), 10, "UTF8");
}

// A current length beyond the declared length gives the declared length's characters.
void parse_s7_string_reads_no_more_than_the_declared_length(void) {
  uint8_t payload[] = {0x0a, 0x08, 'a', 'b', 'c', 'd', 'e', 'f', 'g', 'h'};
  assert_parses_s7_string("abcd", payload, sizeof(payload), 4, "UTF8");
}

void parse_s7_string_refuses_a_missing_length(void) {
  uint8_t payload[] = {0x0a};
  TEST_ASSERT_NULL(parse_s7_string(payload, sizeof(payload), 10, "UTF8"));
}

void parse_s7_string_refuses_an_unknown_encoding(void) {
  uint8_t payload[] = {0x04, 0x02, 'h', 'i', 0x00, 0x00};
  TEST_ASSERT_NULL(parse_s7_string(payload, sizeof(payload), 4, "EBCDIC"));
}

void parse_s7_wstring_reads_a_string(void) {
  uint8_t payload[] = {0x00, 0x04, 0x00, 0x02, 0x00, 'h', 0x00, 'i', 0x00, 0x00, 0x00, 0x00};
  assert_parses_s7_string("hi", payload, sizeof(payload), 4, "UTF16BE");
}

void parse_s7_wstring_reads_an_empty_string(void) {
  uint8_t payload[] = {0x00, 0x04, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00};
  assert_parses_s7_string("", payload, sizeof(payload), 4, "UTF16BE");
}

void parse_s7_wstring_reads_a_string_of_its_maximum_length(void) {
  uint8_t payload[] = {0x00, 0x03, 0x00, 0x03, 0x00, 'a', 0x00, 'b', 0x00, 'c'};
  assert_parses_s7_string("abc", payload, sizeof(payload), 3, "UTF16BE");
}

// U+00E4, U+20AC and U+1F600 (a surrogate pair) come back as UTF-8.
void parse_s7_wstring_reads_non_ascii_characters(void) {
  uint8_t payload[] = {0x00, 0x06, 0x00, 0x04, 0x00, 0xE4, 0x20, 0xAC, 0xD8, 0x3D, 0xDE, 0x00,
                       0x00, 0x00, 0x00, 0x00};
  assert_parses_s7_string("\xC3\xA4\xE2\x82\xAC\xF0\x9F\x98\x80", payload, sizeof(payload), 6, "UTF16BE");
}

// An unpaired surrogate is U+FFFD, as Go's utf16.Decode gives it.
void parse_s7_wstring_replaces_an_unpaired_surrogate(void) {
  uint8_t payload[] = {0x00, 0x02, 0x00, 0x02, 0xD8, 0x3D, 0x00, 'a'};
  assert_parses_s7_string("\xEF\xBF\xBD" "a", payload, sizeof(payload), 2, "UTF16BE");
}

void parse_s7_wstring_refuses_a_string_shorter_than_its_length(void) {
  uint8_t payload[] = {0x00, 0x0a, 0x00, 0x05, 0x00, 'a', 0x00, 'b', 0x00};
  TEST_ASSERT_NULL(parse_s7_string(payload, sizeof(payload), 10, "UTF16BE"));
}

void parse_s7_wstring_refuses_a_missing_length(void) {
  uint8_t payload[] = {0x00, 0x0a, 0x00};
  TEST_ASSERT_NULL(parse_s7_string(payload, sizeof(payload), 10, "UTF16BE"));
}

// The generated data item parser hands the value on and ends in an error for one cut short.
void the_data_item_parser_reads_strings_and_refuses_one_cut_short(void) {
  uint8_t payload[] = {0x04, 0x02, 'h', 'i', 0x00, 0x00};
  plc4c_spi_read_buffer* read_buffer;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_spi_read_buffer_create(payload, sizeof(payload), &read_buffer));
  plc4c_data* value = NULL;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_s7_read_write_data_item_parse(
      plc4x_spi_context_background(), read_buffer, "IEC61131_STRING",
      plc4c_s7_read_write_controller_type_ANY, 4, &value));
  TEST_ASSERT_EQUAL_STRING("hi", value->data.string_value);
  plc4c_data_destroy(value);
  plc4c_spi_read_buffer_destroy(read_buffer);

  uint8_t wide[] = {0x00, 0x04, 0x00, 0x02, 0x00, 0xE4, 0x00, 'x', 0x00, 0x00, 0x00, 0x00};
  TEST_ASSERT_EQUAL_INT(OK, plc4c_spi_read_buffer_create(wide, sizeof(wide), &read_buffer));
  value = NULL;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_s7_read_write_data_item_parse(
      plc4x_spi_context_background(), read_buffer, "IEC61131_WSTRING",
      plc4c_s7_read_write_controller_type_ANY, 4, &value));
  TEST_ASSERT_EQUAL_STRING("\xC3\xA4x", value->data.string_value);
  plc4c_data_destroy(value);
  plc4c_spi_read_buffer_destroy(read_buffer);

  uint8_t cut_short[] = {0x04, 0x04, 'h', 'i'};
  TEST_ASSERT_EQUAL_INT(OK, plc4c_spi_read_buffer_create(cut_short, sizeof(cut_short), &read_buffer));
  value = NULL;
  TEST_ASSERT_EQUAL_INT(PARSE_ERROR, plc4c_s7_read_write_data_item_parse(
      plc4x_spi_context_background(), read_buffer, "IEC61131_STRING",
      plc4c_s7_read_write_controller_type_ANY, 4, &value));
  TEST_ASSERT_NULL(value);
  plc4c_spi_read_buffer_destroy(read_buffer);
}

static void assert_serializes_s7_string(uint8_t* expected, uint16_t expected_length, char* value,
                                        int32_t string_length, char* encoding) {
  plc4c_spi_write_buffer* write_buffer;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_spi_write_buffer_create(expected_length, &write_buffer));
  TEST_ASSERT_EQUAL_INT(OK, plc4c_s7_read_write_serialize_s7_string(write_buffer, value, string_length, encoding));
  TEST_ASSERT_EQUAL_UINT32(expected_length, plc4c_spi_write_get_pos(write_buffer));
  TEST_ASSERT_EQUAL_HEX8_ARRAY(expected, plc4c_spi_write_get_data(write_buffer), expected_length);
  free(plc4c_spi_write_get_data(write_buffer));
  plc4c_spi_write_buffer_destroy(write_buffer);
}

// [max length][current length][max length characters, zero padded], cut to the max length.
void serialize_s7_string_writes_strings_as_plc4go_does(void) {
  uint8_t hi[] = {0x04, 0x02, 'h', 'i', 0x00, 0x00};
  assert_serializes_s7_string(hi, sizeof(hi), "hi", 4, "UTF8");
  uint8_t empty[] = {0x02, 0x00, 0x00, 0x00};
  assert_serializes_s7_string(empty, sizeof(empty), "", 2, "UTF8");
  uint8_t cut[] = {0x03, 0x03, 'a', 'b', 'c'};
  assert_serializes_s7_string(cut, sizeof(cut), "abcdef", 3, "UTF8");
  uint8_t wide[] = {0x00, 0x04, 0x00, 0x03, 0x00, 0xE4, 0xD8, 0x3D, 0xDE, 0x00, 0x00, 0x00};
  assert_serializes_s7_string(wide, sizeof(wide), "\xC3\xA4\xF0\x9F\x98\x80", 4, "UTF16BE");
  // A pair that does not fit is cut after its first unit, as plc4go cuts it.
  uint8_t wide_cut[] = {0x00, 0x02, 0x00, 0x02, 0x00, 'a', 0xD8, 0x3D};
  assert_serializes_s7_string(wide_cut, sizeof(wide_cut), "a\xF0\x9F\x98\x80", 2, "UTF16BE");
}

static plc4c_s7_read_write_s7_address* encode_s7_address(char* address, plc4c_return_code expected) {
  void* item = NULL;
  TEST_ASSERT_EQUAL_INT(expected, plc4c_driver_s7_encode_address(address, &item));
  if (expected != OK) {
    return NULL;
  }
  plc4c_s7_read_write_s7_var_request_parameter_item* parameter_item = item;
  plc4c_s7_read_write_s7_address* s7_address = parameter_item->s7_var_request_parameter_item_address_address;
  free(parameter_item);
  return s7_address;
}

// A string address asks for its characters and its two length bytes (each of 2 bytes for a
// WSTRING), as plc4go does.
void a_string_address_asks_for_the_length_bytes_too(void) {
  plc4c_s7_read_write_s7_address* address = encode_s7_address("%DB1:0:STRING(10)", OK);
  TEST_ASSERT_EQUAL_INT(plc4c_s7_read_write_transport_size_STRING, address->s7_address_any_transport_size);
  TEST_ASSERT_EQUAL_UINT16(12, address->s7_address_any_number_of_elements);
  free(address);
  address = encode_s7_address("%DB1:0:WSTRING(10)", OK);
  TEST_ASSERT_EQUAL_INT(plc4c_s7_read_write_transport_size_WSTRING, address->s7_address_any_transport_size);
  TEST_ASSERT_EQUAL_UINT16(24, address->s7_address_any_number_of_elements);
  free(address);
  address = encode_s7_address("%DB1:0:STRING", OK);
  TEST_ASSERT_EQUAL_UINT16(256, address->s7_address_any_number_of_elements);
  free(address);
  encode_s7_address("%DB1:0:STRING(255)", INVALID_ADDRESS);
  encode_s7_address("%DB1:0:STRING(10)[2]", INVALID_ADDRESS);
  // A count that does not fit the 16 bits of the address, and a length without its ")" (read
  // past the end of the address before, which shows with -fsanitize=address).
  encode_s7_address("%DB1:0:INT[65537]", INVALID_ADDRESS);
  address = encode_s7_address("%DB1:0:WSTRING(10", OK);
  TEST_ASSERT_EQUAL_UINT16(24, address->s7_address_any_number_of_elements);
  free(address);
}

// A read response with a STRING(4) item: the value, and an error code for one cut short.
static plc4c_response_value_item* read_one_item_response(char* address, uint8_t* packet_bytes, uint16_t length,
                                                       plc4c_read_request_execution* execution) {
  void* item_address = NULL;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_driver_s7_encode_address(address, &item_address));
  plc4c_item* item = calloc(1, sizeof(plc4c_item));
  item->address = item_address;
  plc4c_read_request* request = calloc(1, sizeof(plc4c_read_request));
  plc4c_utils_list_create(&request->items);
  plc4c_utils_list_insert_head_value(request->items, item);
  execution->read_request = request;
  execution->read_response = calloc(1, sizeof(plc4c_read_response));
  execution->read_response->read_request = request;

  plc4c_spi_read_buffer* read_buffer;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_spi_read_buffer_create(packet_bytes, length, &read_buffer));
  plc4c_s7_read_write_tpkt_packet* packet = NULL;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_s7_read_write_tpkt_packet_parse(plc4x_spi_context_background(), read_buffer, &packet));
  plc4c_spi_read_buffer_destroy(read_buffer);
  TEST_ASSERT_EQUAL_INT(OK, plc4c_driver_s7_parse_read_response(execution, packet));
  plc4c_driver_s7_destroy_receive_packet(packet);
  TEST_ASSERT_EQUAL_INT(1, plc4c_utils_list_size(execution->read_response->items));
  return execution->read_response->items->head->value;
}

static void delete_nothing(plc4c_list_element* element) {
  (void) element;
}

static void release_read_execution(plc4c_read_request_execution* execution) {
  plc4c_driver_s7_free_read_response(execution->read_response);
  free(execution->read_response);
  plc4c_item* item = execution->read_request->items->head->value;
  plc4c_s7_read_write_s7_var_request_parameter_item* parameter_item = item->address;
  free(parameter_item->s7_var_request_parameter_item_address_address);
  free(parameter_item);
  free(item);
  plc4c_utils_list_delete_elements(execution->read_request->items, delete_nothing);
  free(execution->read_request->items);
  free(execution->read_request);
}

void a_read_response_gives_the_string_or_an_error_for_one_cut_short(void) {
  uint8_t response[] = {0x03, 0x00, 0x00, 0x1F, 0x02, 0xF0, 0x80,
                        0x32, 0x03, 0x00, 0x00, 0x00, 0x01, 0x00, 0x02, 0x00, 0x0A, 0x00, 0x00,
                        0x04, 0x01,
                        0xFF, 0x09, 0x00, 0x06, 0x04, 0x02, 'h', 'i', 0x00, 0x00};
  plc4c_read_request_execution execution = {0};
  plc4c_response_value_item* value_item =
      read_one_item_response("%DB1:0:STRING(4)", response, sizeof(response), &execution);
  TEST_ASSERT_EQUAL_INT(PLC4C_RESPONSE_CODE_OK, value_item->response_code);
  TEST_ASSERT_NOT_NULL(value_item->value);
  TEST_ASSERT_EQUAL_STRING("hi", value_item->value->data.string_value);
  release_read_execution(&execution);

  uint8_t cut_short[] = {0x03, 0x00, 0x00, 0x1B, 0x02, 0xF0, 0x80,
                         0x32, 0x03, 0x00, 0x00, 0x00, 0x01, 0x00, 0x02, 0x00, 0x06, 0x00, 0x00,
                         0x04, 0x01,
                         0xFF, 0x09, 0x00, 0x02, 0x04, 0x04};
  plc4c_read_request_execution cut_execution = {0};
  value_item = read_one_item_response("%DB1:0:STRING(4)", cut_short, sizeof(cut_short), &cut_execution);
  TEST_ASSERT_EQUAL_INT(PLC4C_RESPONSE_CODE_INVALID_DATA, value_item->response_code);
  TEST_ASSERT_NULL(value_item->value);
  release_read_execution(&cut_execution);
}

// An array whose data ends early is an error for the item. The list the values went into was
// freed while the response still used it (-fsanitize=address shows that).
void a_read_response_gives_an_array_or_an_error_for_one_cut_short(void) {
  uint8_t response[] = {0x03, 0x00, 0x00, 0x1D, 0x02, 0xF0, 0x80,
                        0x32, 0x03, 0x00, 0x00, 0x00, 0x01, 0x00, 0x02, 0x00, 0x08, 0x00, 0x00,
                        0x04, 0x01,
                        0xFF, 0x04, 0x00, 0x20, 0x00, 0x01, 0x00, 0x02};
  plc4c_read_request_execution execution = {0};
  plc4c_response_value_item* value_item =
      read_one_item_response("%DB1:0:INT[2]", response, sizeof(response), &execution);
  TEST_ASSERT_EQUAL_INT(PLC4C_RESPONSE_CODE_OK, value_item->response_code);
  TEST_ASSERT_EQUAL_INT(PLC4C_LIST, value_item->value->data_type);
  TEST_ASSERT_EQUAL_INT(2, plc4c_utils_list_size(value_item->value->data.list_value));
  release_read_execution(&execution);

  uint8_t cut_short[] = {0x03, 0x00, 0x00, 0x1B, 0x02, 0xF0, 0x80,
                         0x32, 0x03, 0x00, 0x00, 0x00, 0x01, 0x00, 0x02, 0x00, 0x06, 0x00, 0x00,
                         0x04, 0x01,
                         0xFF, 0x04, 0x00, 0x10, 0x00, 0x01};
  plc4c_read_request_execution cut_execution = {0};
  value_item = read_one_item_response("%DB1:0:INT[2]", cut_short, sizeof(cut_short), &cut_execution);
  TEST_ASSERT_EQUAL_INT(PLC4C_RESPONSE_CODE_INVALID_DATA, value_item->response_code);
  TEST_ASSERT_NULL(value_item->value);
  release_read_execution(&cut_execution);
}

// A WSTRING read asks for its bytes as characters: a WSTRING has no transport size code.
void a_wstring_read_request_asks_for_characters(void) {
  void* item_address = NULL;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_driver_s7_encode_address("%DB1:0:WSTRING(3)", &item_address));
  plc4c_item item = {.name = NULL, .address = item_address};
  plc4c_driver_s7_config* configuration = default_connection_configuration();
  plc4c_connection connection = {0};
  connection.configuration = configuration;
  plc4c_read_request request = {.connection = &connection};
  plc4c_utils_list_create(&request.items);
  plc4c_utils_list_insert_head_value(request.items, &item);

  plc4c_s7_read_write_tpkt_packet* packet = NULL;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_driver_s7_create_s7_read_request(&request, &packet));
  plc4c_s7_read_write_s7_var_request_parameter_item* sent =
      packet->payload->payload->parameter->s7_parameter_read_var_request_items->head->value;
  TEST_ASSERT_EQUAL_INT(plc4c_s7_read_write_transport_size_CHAR,
                        sent->s7_var_request_parameter_item_address_address->s7_address_any_transport_size);
  TEST_ASSERT_EQUAL_UINT16(10, sent->s7_var_request_parameter_item_address_address->s7_address_any_number_of_elements);
  plc4c_driver_s7_destroy_s7_read_request(packet);

  plc4c_utils_list_delete_elements(request.items, delete_nothing);
  free(request.items);
  free(((plc4c_s7_read_write_s7_var_request_parameter_item*) item_address)->s7_var_request_parameter_item_address_address);
  free(item_address);
  free(configuration);
}

// A write sends the string in the S7 layout, not the bytes of the plc4c_data holding it.
static void assert_writes_string(char* address, plc4c_data* value, uint8_t* expected, uint16_t expected_length) {
  void* item_address = NULL;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_driver_s7_encode_address(address, &item_address));
  plc4c_item item = {.name = NULL, .address = item_address};
  plc4c_request_value_item value_item = {.item = &item, .value = value};
  plc4c_driver_s7_config* configuration = default_connection_configuration();
  plc4c_connection connection = {0};
  connection.configuration = configuration;
  plc4c_write_request request = {.connection = &connection};
  plc4c_utils_list_create(&request.items);
  plc4c_utils_list_insert_head_value(request.items, &value_item);

  plc4c_s7_read_write_tpkt_packet* packet = NULL;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_driver_s7_create_s7_write_request(&request, &packet));
  plc4c_s7_read_write_s7_message* message = packet->payload->payload;
  plc4c_s7_read_write_s7_var_request_parameter_item* sent =
      message->parameter->s7_parameter_write_var_request_items->head->value;
  TEST_ASSERT_EQUAL_INT(plc4c_s7_read_write_transport_size_CHAR,
                        sent->s7_var_request_parameter_item_address_address->s7_address_any_transport_size);
  plc4c_s7_read_write_s7_var_payload_data_item* payload =
      message->payload->s7_payload_write_var_request_items->head->value;
  TEST_ASSERT_EQUAL_INT(expected_length, plc4c_utils_list_size(payload->data));
  uint8_t* bytes = plc4c_list_to_byte_array(payload->data);
  TEST_ASSERT_EQUAL_HEX8_ARRAY(expected, bytes, expected_length);
  free(bytes);
  plc4c_driver_s7_destroy_s7_write_request(packet);

  plc4c_utils_list_delete_elements(request.items, delete_nothing);
  free(request.items);
  free(((plc4c_s7_read_write_s7_var_request_parameter_item*) item_address)->s7_var_request_parameter_item_address_address);
  free(item_address);
  free(configuration);
}

// A value that does not suit its address ends the request in an error, and what was built of
// the request is released (the leak shows with -fsanitize=address).
static void assert_write_refused(char* address, plc4c_data* value) {
  void* item_address = NULL;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_driver_s7_encode_address(address, &item_address));
  plc4c_item item = {.name = NULL, .address = item_address};
  plc4c_request_value_item value_item = {.item = &item, .value = value};
  plc4c_driver_s7_config* configuration = default_connection_configuration();
  plc4c_connection connection = {0};
  connection.configuration = configuration;
  plc4c_write_request request = {.connection = &connection};
  plc4c_utils_list_create(&request.items);
  plc4c_utils_list_insert_head_value(request.items, &value_item);

  plc4c_s7_read_write_tpkt_packet* packet = NULL;
  TEST_ASSERT_EQUAL_INT(INVALID_ARGUMENT, plc4c_driver_s7_create_s7_write_request(&request, &packet));
  TEST_ASSERT_NULL(packet);

  plc4c_utils_list_delete_elements(request.items, delete_nothing);
  free(request.items);
  free(((plc4c_s7_read_write_s7_var_request_parameter_item*) item_address)->s7_var_request_parameter_item_address_address);
  free(item_address);
  free(configuration);
}

void a_write_of_a_value_that_does_not_suit_its_address_is_refused(void) {
  plc4c_data* number = plc4c_data_create_int_data(7);
  assert_write_refused("%DB1:0:STRING(4)", number);
  plc4c_data_destroy(number);
  // Before, the bytes behind the string's pointer were copied, as many as its size said.
  plc4c_data* text = plc4c_data_create_string_data(40, strdup("a text longer than a pointer....."));
  assert_write_refused("%DB1:0:INT", text);
  plc4c_data_destroy(text);
}

void a_write_request_sends_strings_in_the_s7_layout(void) {
  char* text = strdup("hi");
  plc4c_data* value = plc4c_data_create_string_data(2, text);
  uint8_t expected[] = {0x04, 0x02, 'h', 'i', 0x00, 0x00};
  assert_writes_string("%DB1:0:STRING(4)", value, expected, sizeof(expected));
  plc4c_data_destroy(value);

  char* wide_text = strdup("\xC3\xA4");
  plc4c_data* wide_value = plc4c_data_create_string_data(2, wide_text);
  uint8_t wide_expected[] = {0x00, 0x02, 0x00, 0x01, 0x00, 0xE4, 0x00, 0x00};
  assert_writes_string("%DB1:0:WSTRING(2)", wide_value, wide_expected, sizeof(wide_expected));
  plc4c_data_destroy(wide_value);
}

// A CHAR is one byte, a WCHAR one UTF-16 code unit, big endian (as plc4go reads them). A WCHAR
// failed to read (the string reader refused "UTF16BE"), and a CHAR kept the string it was read
// into (the leak shows with -fsanitize=address).
void a_read_response_gives_chars_and_wide_chars(void) {
  uint8_t char_response[] = {0x03, 0x00, 0x00, 0x1A, 0x02, 0xF0, 0x80,
                             0x32, 0x03, 0x00, 0x00, 0x00, 0x01, 0x00, 0x02, 0x00, 0x05, 0x00, 0x00,
                             0x04, 0x01,
                             0xFF, 0x09, 0x00, 0x01, 'x'};
  plc4c_read_request_execution execution = {0};
  plc4c_response_value_item* value_item =
      read_one_item_response("%DB1:0:CHAR", char_response, sizeof(char_response), &execution);
  TEST_ASSERT_EQUAL_INT(PLC4C_RESPONSE_CODE_OK, value_item->response_code);
  TEST_ASSERT_NOT_NULL(value_item->value);
  TEST_ASSERT_EQUAL_INT(PLC4C_CHAR, value_item->value->data_type);
  TEST_ASSERT_EQUAL_CHAR('x', value_item->value->data.char_value);
  release_read_execution(&execution);

  uint8_t wchar_response[] = {0x03, 0x00, 0x00, 0x1B, 0x02, 0xF0, 0x80,
                              0x32, 0x03, 0x00, 0x00, 0x00, 0x01, 0x00, 0x02, 0x00, 0x06, 0x00, 0x00,
                              0x04, 0x01,
                              0xFF, 0x09, 0x00, 0x02, 0x20, 0xAC};
  plc4c_read_request_execution wide_execution = {0};
  value_item = read_one_item_response("%DB1:0:WCHAR", wchar_response, sizeof(wchar_response), &wide_execution);
  TEST_ASSERT_EQUAL_INT(PLC4C_RESPONSE_CODE_OK, value_item->response_code);
  TEST_ASSERT_NOT_NULL(value_item->value);
  TEST_ASSERT_EQUAL_INT(PLC4C_WCHAR, value_item->value->data_type);
  TEST_ASSERT_EQUAL_INT(0x20AC, value_item->value->data.wchar_value);
  release_read_execution(&wide_execution);

  // A WCHAR whose second byte is missing is an error for the item.
  uint8_t cut_short[] = {0x03, 0x00, 0x00, 0x1A, 0x02, 0xF0, 0x80,
                         0x32, 0x03, 0x00, 0x00, 0x00, 0x01, 0x00, 0x02, 0x00, 0x05, 0x00, 0x00,
                         0x04, 0x01,
                         0xFF, 0x09, 0x00, 0x01, 0x20};
  plc4c_read_request_execution cut_execution = {0};
  value_item = read_one_item_response("%DB1:0:WCHAR", cut_short, sizeof(cut_short), &cut_execution);
  TEST_ASSERT_EQUAL_INT(PLC4C_RESPONSE_CODE_INVALID_DATA, value_item->response_code);
  TEST_ASSERT_NULL(value_item->value);
  release_read_execution(&cut_execution);
}

// The bytes a write request sends for one value.
static void assert_writes_bytes(char* address, plc4c_data* value, uint8_t* expected, uint16_t expected_length) {
  void* item_address = NULL;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_driver_s7_encode_address(address, &item_address));
  plc4c_item item = {.name = NULL, .address = item_address};
  plc4c_request_value_item value_item = {.item = &item, .value = value};
  plc4c_driver_s7_config* configuration = default_connection_configuration();
  plc4c_connection connection = {0};
  connection.configuration = configuration;
  plc4c_write_request request = {.connection = &connection};
  plc4c_utils_list_create(&request.items);
  plc4c_utils_list_insert_head_value(request.items, &value_item);

  plc4c_s7_read_write_tpkt_packet* packet = NULL;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_driver_s7_create_s7_write_request(&request, &packet));
  plc4c_s7_read_write_s7_var_payload_data_item* payload =
      packet->payload->payload->payload->s7_payload_write_var_request_items->head->value;
  TEST_ASSERT_EQUAL_INT(expected_length, plc4c_utils_list_size(payload->data));
  uint8_t* bytes = plc4c_list_to_byte_array(payload->data);
  TEST_ASSERT_EQUAL_HEX8_ARRAY(expected, bytes, expected_length);
  free(bytes);
  plc4c_driver_s7_destroy_s7_write_request(packet);

  plc4c_utils_list_delete_elements(request.items, delete_nothing);
  free(request.items);
  free(((plc4c_s7_read_write_s7_var_request_parameter_item*) item_address)->s7_var_request_parameter_item_address_address);
  free(item_address);
  free(configuration);
}

// A WCHAR is written as its UTF-16 code unit, big endian, as plc4go writes it (it went out as the
// bytes of a wchar_t in memory order). A character that needs two code units does not fit.
void a_write_request_sends_chars_and_wide_chars(void) {
  plc4c_data* value = plc4c_data_create_char_data('x');
  uint8_t expected[] = {'x'};
  assert_writes_bytes("%DB1:0:CHAR", value, expected, sizeof(expected));
  plc4c_data_destroy(value);

  plc4c_data* wide_value = plc4c_data_create_wchar_data(0x20AC);
  TEST_ASSERT_EQUAL_INT(PLC4C_WCHAR, wide_value->data_type);
  uint8_t wide_expected[] = {0x20, 0xAC};
  assert_writes_bytes("%DB1:0:WCHAR", wide_value, wide_expected, sizeof(wide_expected));
  plc4c_data_destroy(wide_value);

#if WCHAR_MAX > 0xFFFF
  plc4c_data* too_wide = plc4c_data_create_wchar_data(0x1F600);
  assert_write_refused("%DB1:0:WCHAR", too_wide);
  plc4c_data_destroy(too_wide);
#endif
}

// A default STRING (254 characters) takes 256 bytes on the wire. The generated serializer counted
// the elements of an array in a uint8_t, so it wrote none of those 256 bytes (256 is 0 in a
// byte) and the packet went out with zeros where the string should be.
void a_write_of_more_than_255_bytes_is_serialized_whole(void) {
  char text[255];
  for (int i = 0; i < 254; i++) {
    text[i] = (char) ('a' + (i % 26));
  }
  text[254] = '\0';
  plc4c_data* value = plc4c_data_create_string_data(254, strdup(text));

  void* item_address = NULL;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_driver_s7_encode_address("%DB1:0:STRING", &item_address));
  plc4c_item item = {.name = NULL, .address = item_address};
  plc4c_request_value_item value_item = {.item = &item, .value = value};
  plc4c_driver_s7_config* configuration = default_connection_configuration();
  plc4c_connection connection = {0};
  connection.configuration = configuration;
  plc4c_write_request request = {.connection = &connection};
  plc4c_utils_list_create(&request.items);
  plc4c_utils_list_insert_head_value(request.items, &value_item);

  plc4c_s7_read_write_tpkt_packet* packet = NULL;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_driver_s7_create_s7_write_request(&request, &packet));
  uint16_t packet_size = plc4c_s7_read_write_tpkt_packet_length_in_bytes(plc4x_spi_context_background(), packet);
  plc4c_spi_write_buffer* write_buffer;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_spi_write_buffer_create(packet_size, &write_buffer));
  TEST_ASSERT_EQUAL_INT(OK, plc4c_s7_read_write_tpkt_packet_serialize(plc4x_spi_context_background(), write_buffer, packet));
  TEST_ASSERT_EQUAL_UINT32(packet_size, plc4c_spi_write_get_pos(write_buffer));

  // The packet ends with the item: [max length 254][current length 254][254 characters].
  uint8_t expected[256];
  expected[0] = 254;
  expected[1] = 254;
  memcpy(expected + 2, text, 254);
  TEST_ASSERT_TRUE(packet_size > sizeof(expected));
  TEST_ASSERT_EQUAL_HEX8_ARRAY(expected, plc4c_spi_write_get_data(write_buffer) + packet_size - sizeof(expected),
                               sizeof(expected));
  // The item's data length counts those 256 bytes.
  uint8_t* data = plc4c_spi_write_get_data(write_buffer);
  TEST_ASSERT_EQUAL_UINT16(256, (data[packet_size - 258] << 8) | data[packet_size - 257]);

  free(plc4c_spi_write_get_data(write_buffer));
  plc4c_spi_write_buffer_destroy(write_buffer);
  plc4c_driver_s7_destroy_s7_write_request(packet);
  plc4c_data_destroy(value);
  plc4c_utils_list_delete_elements(request.items, delete_nothing);
  free(request.items);
  free(((plc4c_s7_read_write_s7_var_request_parameter_item*) item_address)->s7_var_request_parameter_item_address_address);
  free(item_address);
  free(configuration);
}

void setUp(void) {}

void tearDown(void) {}

int main(void) {
  UNITY_BEGIN();

  RUN_TEST(parse_refuses_a_context_already_at_the_bound);
  RUN_TEST(parse_cotp_connection_request);
  RUN_TEST(parse_a_length_array_past_the_first_255_bytes);
  RUN_TEST(parse_refuses_a_length_array_longer_than_the_buffer);
  RUN_TEST(parse_refuses_user_data_without_parameter_items);
  RUN_TEST(parse_cotp_connection_response);
  RUN_TEST(parse_s7_communication_setup_request);
  RUN_TEST(parse_s7_communication_setup_response);
  RUN_TEST(parse_s7_read_plc_type_request);
  RUN_TEST(parse_s7_read_plc_type_response);
  RUN_TEST(parse_s7_read_request);
  RUN_TEST(parse_s7_read_response);
  RUN_TEST(parse_s7_read_error_response);
  RUN_TEST(parse_s7_write_request);
  RUN_TEST(parse_s7_write_response);
  RUN_TEST(connect_without_a_port_uses_the_iso_on_tcp_port);
  RUN_TEST(a_default_connection_asks_for_the_pdu_length_plc4go_asks_for);
  RUN_TEST(a_default_connection_sends_the_tsaps_of_the_default_rack_and_slot);
  RUN_TEST(the_generated_options_are_those_of_the_current_specification);
  RUN_TEST(the_driver_has_the_declared_protocol_code_transport_and_port);
  RUN_TEST(a_connection_without_options_has_the_declared_defaults);
  RUN_TEST(the_device_groups_have_the_values_of_the_mspec);
  RUN_TEST(the_tsaps_come_from_the_configured_device_groups);
  RUN_TEST(a_parsed_string_can_be_released);
  RUN_TEST(a_parsed_wstring_can_be_released);
  RUN_TEST(parse_s7_string_refuses_a_string_shorter_than_its_length);
  RUN_TEST(parse_s7_char_refuses_an_empty_buffer);
  RUN_TEST(parse_s7_string_reads_a_string);
  RUN_TEST(parse_s7_string_reads_an_empty_string);
  RUN_TEST(parse_s7_string_reads_a_string_of_its_maximum_length);
  RUN_TEST(parse_s7_string_reads_a_string_without_its_padding);
  RUN_TEST(parse_s7_string_reads_no_more_than_the_declared_length);
  RUN_TEST(parse_s7_string_refuses_a_missing_length);
  RUN_TEST(parse_s7_string_refuses_an_unknown_encoding);
  RUN_TEST(parse_s7_wstring_reads_a_string);
  RUN_TEST(parse_s7_wstring_reads_an_empty_string);
  RUN_TEST(parse_s7_wstring_reads_a_string_of_its_maximum_length);
  RUN_TEST(parse_s7_wstring_reads_non_ascii_characters);
  RUN_TEST(parse_s7_wstring_replaces_an_unpaired_surrogate);
  RUN_TEST(parse_s7_wstring_refuses_a_string_shorter_than_its_length);
  RUN_TEST(parse_s7_wstring_refuses_a_missing_length);
  RUN_TEST(the_data_item_parser_reads_strings_and_refuses_one_cut_short);
  RUN_TEST(serialize_s7_string_writes_strings_as_plc4go_does);
  RUN_TEST(a_string_address_asks_for_the_length_bytes_too);
  RUN_TEST(a_read_response_gives_the_string_or_an_error_for_one_cut_short);
  RUN_TEST(a_wstring_read_request_asks_for_characters);
  RUN_TEST(a_write_request_sends_strings_in_the_s7_layout);
  RUN_TEST(a_write_of_a_value_that_does_not_suit_its_address_is_refused);
  RUN_TEST(a_read_response_gives_an_array_or_an_error_for_one_cut_short);
  RUN_TEST(a_write_of_more_than_255_bytes_is_serialized_whole);
  RUN_TEST(a_read_response_gives_chars_and_wide_chars);
  RUN_TEST(a_write_request_sends_chars_and_wide_chars);

  // Run the address parser tests ...
  // TODO: Commented out as it seems to only fail while doing releases :-/
  //RUN_TEST(s7_address_parser_test);

  parser_serializer_test_s7_read_write();

  return UNITY_END();
}
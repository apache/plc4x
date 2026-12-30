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
  TEST_ASSERT_NULL(plc4c_s7_read_write_parse_s7_string(read_buffer, 10, "UTF-8"));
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

  // Run the address parser tests ...
  // TODO: Commented out as it seems to only fail while doing releases :-/
  //RUN_TEST(s7_address_parser_test);

  parser_serializer_test_s7_read_write();

  return UNITY_END();
}
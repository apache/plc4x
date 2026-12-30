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

#include <plc4c/connection.h>
#include <plc4c/read.h>
#include <plc4c/spi/types_private.h>
#include <plc4c/system.h>
#include <plc4c/write.h>
#include <plc4c/transport_dummy.h>
#include <plc4c/transport_serial.h>
#include "plc4c/driver_simulated.h"

static plc4c_system* create_system(void) {
  plc4c_system* system = NULL;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_system_create(&system));
  TEST_ASSERT_EQUAL_INT(OK, plc4c_system_add_driver(system, plc4c_driver_simulated_create()));
  TEST_ASSERT_EQUAL_INT(OK, plc4c_system_add_transport(system, plc4c_transport_dummy_create()));
  TEST_ASSERT_EQUAL_INT(OK, plc4c_system_add_transport(system, plc4c_transport_serial_create()));
  return system;
}

static void loop_until_connected(plc4c_system* system, plc4c_connection* connection) {
  for (int i = 0; i < 10 && !plc4c_connection_get_connected(connection); i++) {
    TEST_ASSERT_EQUAL_INT(OK, plc4c_system_loop(system));
  }
  TEST_ASSERT_TRUE(plc4c_connection_get_connected(connection));
}

// The simulated driver has no configuration and the dummy transport (its default) none either:
// connecting must not call a configure function neither of them provides.
void connect_with_the_simulated_driver_over_the_dummy_transport(void) {
  plc4c_system* system = create_system();
  plc4c_connection* connection = NULL;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_system_connect(system, "simulated://foo", &connection));
  TEST_ASSERT_NULL(connection->configuration);
  TEST_ASSERT_NULL(connection->transport_configuration);
  loop_until_connected(system, connection);
  plc4c_system_destroy(system);
}

void connect_with_the_simulated_driver_over_the_serial_transport(void) {
  plc4c_system* system = create_system();
  plc4c_connection* connection = NULL;
  TEST_ASSERT_EQUAL_INT(OK,
                        plc4c_system_connect(system, "simulated:serial://ttyS0", &connection));
  TEST_ASSERT_NULL(connection->transport_configuration);
  loop_until_connected(system, connection);
  plc4c_system_destroy(system);
}

// Destroying a request hands it to the driver's free function first.
void destroy_requests_of_a_simulated_connection(void) {
  plc4c_system* system = create_system();
  plc4c_connection* connection = NULL;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_system_connect(system, "simulated://foo", &connection));
  loop_until_connected(system, connection);

  plc4c_read_request* read_request = NULL;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_connection_create_read_request(connection, &read_request));
  plc4c_read_request_destroy(read_request);

  plc4c_write_request* write_request = NULL;
  TEST_ASSERT_EQUAL_INT(OK, plc4c_connection_create_write_request(connection, &write_request));
  plc4c_write_request_destroy(write_request);

  plc4c_system_destroy(system);
}

void setUp(void) {}

void tearDown(void) {}

int main(void) {
  UNITY_BEGIN();

  RUN_TEST(connect_with_the_simulated_driver_over_the_dummy_transport);
  RUN_TEST(connect_with_the_simulated_driver_over_the_serial_transport);
  RUN_TEST(destroy_requests_of_a_simulated_connection);

  return UNITY_END();
}

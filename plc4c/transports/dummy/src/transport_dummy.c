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

#include <plc4c/spi/types_private.h>
#include <plc4c/transport_dummy.h>
#include <stdlib.h>

plc4c_transport *plc4c_transport_dummy_create() {
  plc4c_transport *transport =
      (plc4c_transport *)calloc(1, sizeof(plc4c_transport));
  transport->transport_code = "dummy";
  transport->transport_name = "Dummy driver not actually doing any IO";
  // The dummy transport has no configuration.
  transport->configure = NULL;
  transport->open = NULL;
  transport->close = NULL;
  transport->send_message = NULL;
  transport->select_message = NULL;
  return transport;
}

#[[
  Licensed to the Apache Software Foundation (ASF) under one
  or more contributor license agreements.  See the NOTICE file
  distributed with this work for additional information
  regarding copyright ownership.  The ASF licenses this file
  to you under the Apache License, Version 2.0 (the
  "License"); you may not use this file except in compliance
  with the License.  You may obtain a copy of the License at

      https://www.apache.org/licenses/LICENSE-2.0

  Unless required by applicable law or agreed to in writing,
  software distributed under the License is distributed on an
  "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
  KIND, either express or implied.  See the License for the
  specific language governing permissions and limitations
  under the License.
]]

# Add the generated sources
file(GLOB generatedSources "../../generated-sources/modbus/src/*.c")

add_library(plc4c-driver-modbus
        src/driver_modbus.c
        src/driver_modbus_encode_decode.c
        src/driver_modbus_packets.c
        src/driver_modbus_sm_connect.c
        src/driver_modbus_sm_disconnect.c
        src/driver_modbus_sm_read.c
        src/driver_modbus_sm_write.c
        src/driver_modbus_static.c
        ${generatedSources})

target_include_directories(plc4c-driver-modbus
        PUBLIC
        "include"
        "../../api/include"
        "../../spi/include"
        "../../generated-sources/modbus/include")

target_link_libraries(plc4c-driver-modbus plc4c-spi ${CMAKE_DL_LIBS})
if (BUILD_PHASE STREQUAL test-compile)
    add_executable(plc4c-driver-modbus-test
            test/modbus_test.c
            )

    target_link_libraries(plc4c-driver-modbus-test
            plc4c-driver-modbus
            plc4c-transport-tcp
            unity
            )
    add_test(NAME plc4c-driver-modbus-test COMMAND plc4c-driver-modbus-test)

    # The SHA-256 of modbus.options (its text with LF line breaks), so the test fails when the generated
    # modbus_options.h is older than the specification. Re-read when the file changes.
    set(MODBUS_OPTIONS_FILE
            "${CMAKE_CURRENT_SOURCE_DIR}/../../../protocols/modbus/src/main/resources/protocols/modbus/modbus.options")
    if (EXISTS "${MODBUS_OPTIONS_FILE}")
        set_property(DIRECTORY APPEND PROPERTY CMAKE_CONFIGURE_DEPENDS "${MODBUS_OPTIONS_FILE}")
        file(READ "${MODBUS_OPTIONS_FILE}" MODBUS_OPTIONS_TEXT)
        string(REPLACE "\r\n" "\n" MODBUS_OPTIONS_TEXT "${MODBUS_OPTIONS_TEXT}")
        string(REPLACE "\r" "\n" MODBUS_OPTIONS_TEXT "${MODBUS_OPTIONS_TEXT}")
        string(SHA256 MODBUS_OPTIONS_SHA256 "${MODBUS_OPTIONS_TEXT}")
        target_compile_definitions(plc4c-driver-modbus-test PRIVATE
                MODBUS_OPTIONS_SPEC_SHA256="${MODBUS_OPTIONS_SHA256}")
    endif ()
endif ()

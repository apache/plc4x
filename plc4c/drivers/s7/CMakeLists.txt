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
file(GLOB generatedSources "../../generated-sources/s7/src/*.c")

add_library(plc4c-driver-s7
        src/driver_s7.c
        src/driver_s7_encode_decode.c
        src/driver_s7_packets.c
        src/driver_s7_sm_connect.c
        src/driver_s7_sm_disconnect.c
        src/driver_s7_sm_read.c
        src/driver_s7_sm_write.c
        ${generatedSources} include/plc4c/driver_s7_static.h src/driver_s7_static.c)

target_include_directories(
        plc4c-driver-s7
        PUBLIC
        "include"
        "../../api/include"
        "../../spi/include"
        "../../generated-sources/s7/include")

target_link_libraries(plc4c-driver-s7
        plc4c-spi)

if (BUILD_PHASE STREQUAL test-compile)
    add_executable(plc4c-driver-s7-test
            test/s7_address_parser_test.c
            test/s7_test.c
            ../../spi/test/utils/test_utils.c
            ../../generated-sources/s7/test/ParserSerializerTestsuite.c
            )

    IF (NOT WIN32)
        target_link_libraries(plc4c-driver-s7-test
                plc4c-driver-s7
                plc4c-transport-tcp
                unity
                m
                )
    ELSE()
        target_link_libraries(plc4c-driver-s7-test
                plc4c-driver-s7
                plc4c-transport-tcp
                unity
                )
    ENDIF()
    add_test(NAME plc4c-driver-s7-test COMMAND plc4c-driver-s7-test)

    # The SHA-256 of s7.options (its text with LF line breaks), so the test fails when the generated
    # s7_options.h is older than the specification. Re-read when the file changes.
    set(S7_OPTIONS_FILE
            "${CMAKE_CURRENT_SOURCE_DIR}/../../../protocols/s7/src/main/resources/protocols/s7/s7.options")
    if (EXISTS "${S7_OPTIONS_FILE}")
        set_property(DIRECTORY APPEND PROPERTY CMAKE_CONFIGURE_DEPENDS "${S7_OPTIONS_FILE}")
        file(READ "${S7_OPTIONS_FILE}" S7_OPTIONS_TEXT)
        string(REPLACE "\r\n" "\n" S7_OPTIONS_TEXT "${S7_OPTIONS_TEXT}")
        string(REPLACE "\r" "\n" S7_OPTIONS_TEXT "${S7_OPTIONS_TEXT}")
        string(SHA256 S7_OPTIONS_SHA256 "${S7_OPTIONS_TEXT}")
        target_compile_definitions(plc4c-driver-s7-test PRIVATE
                S7_OPTIONS_SPEC_SHA256="${S7_OPTIONS_SHA256}")
    endif ()
endif ()
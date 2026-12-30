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
#ifndef PLC4C_SPI_EVALUATION_HELPER_H_
#define PLC4C_SPI_EVALUATION_HELPER_H_

#include <stddef.h>
#include <stdint.h>
#include <stdbool.h>
#include <plc4c/utils/list.h>

bool plc4c_spi_evaluation_helper_equals(int a, int b);

double plc4c_spi_evaluation_helper_ceil(double a);

// The number of elements, as wide as plc4c_utils_list_size gives it (COUNT in an mspec).
size_t plc4c_spi_evaluation_helper_count(plc4c_list* a);

uint8_t plc4c_spi_evaluation_helper_array_size_in_bytes(plc4c_list* a);

#endif  // PLC4C_SPI_EVALUATION_HELPER_H_

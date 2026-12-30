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
package org.apache.plc4x.java.spi.config.annotations;

import java.lang.annotation.ElementType;
import java.lang.annotation.Retention;
import java.lang.annotation.RetentionPolicy;
import java.lang.annotation.Target;

/**
 * Marks an option that a protocol's options specification declares
 * ({@code protocols/<protocol>/src/main/resources/protocols/<protocol>/<protocol>.options}). The code generator puts it
 * on every field it generates from a specification, with the specification's range and values, and
 * {@code ConfigurationFactory} reads the value the way the specification spells it and refuses anything else, as
 * PLC4Go's generated parser does (its {@code spi/options} helpers):
 *
 * <ul>
 *   <li>{@code boolean}: {@code true} or {@code false} in any case, nothing else (not {@code 1}, {@code yes});</li>
 *   <li>{@code int}, {@code long}: decimal digits, a sign only where the range allows a negative value, from
 *       {@link #min()} to {@link #max()} and within the field's type;</li>
 *   <li>{@code double}: decimal digits with an optional fraction and sign, no exponent, no {@code NaN}, finite;</li>
 *   <li>{@code String} with {@link #values()}: one of them in any case, stored as the specification writes it;</li>
 *   <li>an enum: one of {@link #values()} exactly as written;</li>
 *   <li>any other {@code String}, a {@code File} or a field with a {@code ParameterConverter}: as before.</li>
 * </ul>
 *
 * <p>A value that breaks the rule fails the configuration with a
 * {@link org.apache.plc4x.java.spi.config.exceptions.ConfigurationException} that names the option, the value and
 * what is allowed. Fields without this annotation are read as they always were.</p>
 */
@Target(ElementType.FIELD)
@Retention(RetentionPolicy.RUNTIME)
public @interface Specified {

    /**
     * The smallest value of an {@code int} or {@code long} option: the start of the specification's range. Left at
     * its default, the field's type is the limit.
     */
    long min() default Long.MIN_VALUE;

    /**
     * The largest value of an {@code int} or {@code long} option: the end of the specification's range. Left at its
     * default, the field's type is the limit.
     */
    long max() default Long.MAX_VALUE;

    /**
     * The values a {@code String} or enum option takes, as the specification writes them; empty for any value.
     */
    String[] values() default {};

}

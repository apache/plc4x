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
package org.apache.plc4x.language.c;

import freemarker.cache.ClassTemplateLoader;
import freemarker.template.Configuration;
import freemarker.template.Template;
import freemarker.template.TemplateException;
import freemarker.template.TemplateExceptionHandler;
import java.util.Set;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpec;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpecs;
import org.apache.plc4x.plugins.codegenerator.protocol.freemarker.FreemarkerLanguageOutput;
import org.apache.plc4x.plugins.codegenerator.protocol.freemarker.FreemarkerLanguageTemplateHelper;
import org.apache.plc4x.plugins.codegenerator.types.definitions.TypeDefinition;
import org.apache.plc4x.plugins.codegenerator.types.exceptions.GenerationException;

import java.io.File;
import java.io.IOException;
import java.util.Arrays;
import java.util.Collections;
import java.util.List;
import java.util.Locale;
import java.util.Map;

public class CLanguageOutput extends FreemarkerLanguageOutput {

    /**
     * The output flavor that writes what a protocol's PLC4C drivers have of its options specification
     * ({@code <protocol>.options} beside the mspec) instead of the protocol's types.
     */
    public static final String CONFIGURATION_FLAVOR = "configuration";

    @Override
    public String getName() {
        return "C";
    }

    @Override
    public Set<String> supportedOptions() {
        return Collections.emptySet();
    }

    @Override
    public List<String> supportedOutputFlavors() {
        return Arrays.asList("read-write", CONFIGURATION_FLAVOR);
    }

    @Override
    public void generate(File outputDir, String version, String languageName, String protocolName, String outputFlavor,
                         Map<String, TypeDefinition> types, Map<String, Object> options) throws GenerationException {
        if (!CONFIGURATION_FLAVOR.equals(outputFlavor)) {
            super.generate(outputDir, version, languageName, protocolName, outputFlavor, types, options);
            return;
        }
        generateOptions(outputDir, OptionsSpecs.load(protocolName, getClass().getClassLoader()), protocolName);
    }

    /**
     * Writes the options header of a specification (package-visible for the tests).
     */
    void generateOptions(File outputDir, OptionsSpec spec, String protocolName) throws GenerationException {
        COptionsHelper helper = new COptionsHelper(spec, protocolName);
        Configuration configuration = new Configuration(Configuration.VERSION_2_3_28);
        configuration.setDefaultEncoding("UTF-8");
        // Template built-ins such as ?upper_case use the configuration's locale; keep the
        // generated code the same whatever the default locale of the build is.
        configuration.setLocale(Locale.ROOT);
        configuration.setTemplateExceptionHandler(TemplateExceptionHandler.RETHROW_HANDLER);
        configuration.setLogTemplateExceptions(false);
        configuration.setWrapUncheckedExceptions(true);
        configuration.setTemplateLoader(new ClassTemplateLoader(CLanguageOutput.class, "/"));
        try {
            Template template = configuration.getTemplate("templates/c/options-template.h.ftlh");
            renderTemplate(outputDir, template, Map.of("helper", helper));
        } catch (IOException | TemplateException e) {
            throw new GenerationException("Error generating the options of " + protocolName, e);
        }
    }

    @Override
    protected List<Template> getSpecTemplates(Configuration freemarkerConfiguration) throws IOException {
        return Collections.emptyList();
    }

    @Override
    protected List<Template> getConstantsTemplates(Configuration freemarkerConfiguration) throws IOException {
        return Arrays.asList(
            freemarkerConfiguration.getTemplate("templates/c/constants-template.h.ftlh"),
            freemarkerConfiguration.getTemplate("templates/c/constants-template.c.ftlh")
        );
    }

    @Override
    protected List<Template> getComplexTypeTemplates(Configuration freemarkerConfiguration) throws IOException {
        return Arrays.asList(
            freemarkerConfiguration.getTemplate("templates/c/complex-type-template.h.ftlh"),
            freemarkerConfiguration.getTemplate("templates/c/complex-type-template.c.ftlh")
        );
    }

    @Override
    protected List<Template> getEnumTypeTemplates(Configuration freemarkerConfiguration) throws IOException {
        return Arrays.asList(
            freemarkerConfiguration.getTemplate("templates/c/enum-template.h.ftlh"),
            freemarkerConfiguration.getTemplate("templates/c/enum-template.c.ftlh"));
    }

    @Override
    protected List<Template> getDataIoTemplates(Configuration freemarkerConfiguration) throws IOException {
        return Arrays.asList(
            freemarkerConfiguration.getTemplate("templates/c/data-io-template.h.ftlh"),
            freemarkerConfiguration.getTemplate("templates/c/data-io-template.c.ftlh"));
    }

    @Override
    protected FreemarkerLanguageTemplateHelper getHelper(TypeDefinition thisType, String protocolName, String flavorName,
                                                         Map<String, TypeDefinition> types,
                                                         Map<String, Object> options) {
        return new CLanguageTemplateHelper(thisType, protocolName, flavorName, types);
    }

}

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
package org.apache.plc4x.language.go;

import freemarker.cache.ClassTemplateLoader;
import freemarker.template.Configuration;
import freemarker.template.Template;
import freemarker.template.TemplateException;
import freemarker.template.TemplateExceptionHandler;
import org.apache.plc4x.plugins.codegenerator.language.mspec.options.OptionsSpecs;
import org.apache.plc4x.plugins.codegenerator.protocol.freemarker.FreemarkerLanguageOutput;
import org.apache.plc4x.plugins.codegenerator.protocol.freemarker.FreemarkerLanguageTemplateHelper;
import org.apache.plc4x.plugins.codegenerator.types.definitions.TypeDefinition;
import org.apache.plc4x.plugins.codegenerator.types.exceptions.GenerationException;

import java.io.File;
import java.io.IOException;
import java.util.*;

public class GoLanguageOutput extends FreemarkerLanguageOutput {

    /**
     * The output flavor that generates a driver's connection options from the protocol's options specification
     * ({@code <protocol>.options} beside the mspec) instead of the protocol's types.
     */
    public static final String CONFIGURATION_FLAVOR = "configuration";

    @Override
    public String getName() {
        return "Go";
    }

    @Override
    public Set<String> supportedOptions() {
        return new HashSet<>(List.of(
            // Map containing the type-names for external types.
            "externalTypes"));
    }

    @Override
    public List<String> supportedOutputFlavors() {
        return Arrays.asList("read-write", "read-only", "passive", CONFIGURATION_FLAVOR);
    }

    @Override
    public void generate(File outputDir, String version, String languageName, String protocolName, String outputFlavor,
                         Map<String, TypeDefinition> types, Map<String, Object> options) throws GenerationException {
        if (!CONFIGURATION_FLAVOR.equals(outputFlavor)) {
            super.generate(outputDir, version, languageName, protocolName, outputFlavor, types, options);
            return;
        }
        GoOptionsHelper helper = new GoOptionsHelper(
            OptionsSpecs.load(protocolName, getClass().getClassLoader()), protocolName);
        Configuration configuration = new Configuration(Configuration.VERSION_2_3_28);
        configuration.setDefaultEncoding("UTF-8");
        // Template built-ins such as ?upper_case use the configuration's locale; keep the
        // generated code the same whatever the default locale of the build is.
        configuration.setLocale(Locale.ROOT);
        configuration.setTemplateExceptionHandler(TemplateExceptionHandler.RETHROW_HANDLER);
        configuration.setLogTemplateExceptions(false);
        configuration.setWrapUncheckedExceptions(true);
        configuration.setTemplateLoader(new ClassTemplateLoader(GoLanguageOutput.class, "/"));
        try {
            Template template = configuration.getTemplate("templates/go/options-template.go.ftlh");
            renderTemplate(outputDir, template, Map.of("helper", helper));
        } catch (IOException | TemplateException e) {
            throw new GenerationException("Error generating the options of " + protocolName, e);
        }
    }

    @Override
    protected List<Template> getSpecTemplates(Configuration freemarkerConfiguration) throws IOException {
        return Arrays.asList(
            freemarkerConfiguration.getTemplate("templates/go/parser-factory-template.go.ftlh"),
            freemarkerConfiguration.getTemplate("templates/go/xml-parser-factory-template.go.ftlh"));
    }

    @Override
    protected List<Template> getConstantsTemplates(Configuration freemarkerConfiguration) throws IOException {
        return List.of(freemarkerConfiguration.getTemplate("templates/go/constants-template.go.ftlh"));
    }

    @Override
    protected List<Template> getComplexTypeTemplates(Configuration freemarkerConfiguration) throws IOException {
        return Collections.singletonList(
            freemarkerConfiguration.getTemplate("templates/go/complex-type-template.go.ftlh"));
    }

    @Override
    protected List<Template> getEnumTypeTemplates(Configuration freemarkerConfiguration) throws IOException {
        return Collections.singletonList(
            freemarkerConfiguration.getTemplate("templates/go/enum-template.go.ftlh"));
    }

    @Override
    protected List<Template> getDataIoTemplates(Configuration freemarkerConfiguration) throws IOException {
        return Collections.singletonList(
            freemarkerConfiguration.getTemplate("templates/go/data-io-template.go.ftlh"));
    }

    protected List<Template> getMiscTemplates(Configuration freemarkerConfiguration) throws IOException {
        return Collections.singletonList(
            freemarkerConfiguration.getTemplate("templates/go/plc4x_common.go.ftlh"));
    }

    @Override
    protected FreemarkerLanguageTemplateHelper getHelper(TypeDefinition thisType, String protocolName, String flavorName, Map<String, TypeDefinition> types,
                                                         Map<String, Object> options) {
        return new GoLanguageTemplateHelper(thisType, protocolName, flavorName, types, options);
    }

}

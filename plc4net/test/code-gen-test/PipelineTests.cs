//
// Licensed to the Apache Software Foundation (ASF) under one
// or more contributor license agreements.  See the NOTICE file
// distributed with this work for additional information
// regarding copyright ownership.  The ASF licenses this file
// to you under the Apache License, Version 2.0 (the
// "License"); you may not use this file except in compliance
// with the License.  You may obtain a copy of the License at
//
//      https://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.
//

using System;
using System.Diagnostics;
using System.IO;
using System.Linq;
using System.Security;
using org.apache.plc4net.tools.codegen;
using org.apache.plc4net.tools.codegen.model;
using org.apache.plc4net.tools.codegen.model.fields;
using org.apache.plc4net.tools.codegen.output;
using Xunit;

namespace org.apache.plc4net.test.codegen
{
    /// <summary>
    /// End-to-end for the pure-.NET mspec toolchain: text → type-model IR
    /// (<see cref="MspecModelBuilder"/>) → C# (<see cref="CSharpGenerator"/>).
    /// These tests cover the IR and emitted C# shapes without requiring a
    /// generated protocol model to be checked in with the tool itself.
    /// </summary>
    public class PipelineTests
    {
        // ── IR ──────────────────────────────────────────────────

        [Fact]
        public void A_plain_type_has_its_fields_in_order()
        {
            var model = MspecModelBuilder.Build(@"
[type Item
    [simple uint 8  referenceType]
    [simple uint 16 fileNumber]
]
");
            var item = Assert.Single(model.Types);
            Assert.Equal("Item", item.Name);
            Assert.Equal(new[] { "referenceType", "fileNumber" }, item.Fields.Select(f => f.Name));
            var f0 = Assert.IsType<SimpleField>(item.Fields[0]);
            var t0 = Assert.IsType<SimpleTypeReference>(f0.Type);
            Assert.Equal(8, t0.SizeInBits);
        }

        [Fact]
        public void A_discriminated_type_lifts_its_cases_to_top_level_children()
        {
            var model = MspecModelBuilder.Build(@"
[discriminatedType Pdu(bit response)
    [discriminator uint 8 code]
    [typeSwitch code
        ['0x01' PduA [simple uint 16 a]]
        ['0x02' PduB [simple uint 16 b]]
    ]
]
");
            var parent = model.FindType("Pdu");
            Assert.NotNull(parent);
            Assert.True(parent.IsDiscriminatedParent);

            var a = model.FindType("PduA");
            Assert.NotNull(a);
            Assert.Equal("Pdu", a.ParentName);
            Assert.True(a.IsDiscriminatedChild);
            Assert.NotNull(a.DiscriminatorValues);
            Assert.Single(a.DiscriminatorValues);

            Assert.NotNull(parent.TypeSwitch);
            Assert.Equal(new[] { "PduA", "PduB" }, parent.TypeSwitch.CaseNames);
        }

        [Fact]
        public void An_enum_carries_its_base_type_and_values()
        {
            var model = MspecModelBuilder.Build("[enum uint 8 E ['1' A] ['2' B]]");
            var e = Assert.Single(model.Enums);
            Assert.NotNull(e.BaseType);
            Assert.Equal(SimpleTypeReference.Base.UInt, e.BaseType.BaseType);
            Assert.Equal(8, e.BaseType.SizeInBits);
            Assert.Equal(new[] { "A", "B" }, e.Values.Select(v => v.Name));
        }

        [Fact]
        public void An_enum_typed_field_resolves_to_an_enum_reference()
        {
            var model = MspecModelBuilder.Build(@"
[enum uint 8 ErrorCode ['1' BAD]]
[type Err [simple ErrorCode code]]
");
            var errType = model.FindType("Err");
            Assert.NotNull(errType);
            Assert.IsType<EnumTypeReference>(errType.Fields[0].Type);
        }

        // ── generation ──────────────────────────────────────────

        [Fact]
        public void Generates_a_file_per_type_and_enum()
        {
            var model = MspecModelBuilder.Build(@"
[enum uint 8 E ['1' A]]
[type T [simple uint 8 x]]
");
            var files = new CSharpGenerator(model, "demo", "demo.readwrite").Generate();
            Assert.Contains("model/T.cs", files.Keys);
            Assert.Contains("model/E.cs", files.Keys);
        }

        [Fact]
        public void A_generated_type_has_parse_serialize_and_length()
        {
            var model = MspecModelBuilder.Build("[type T [simple uint 16 startingAddress]]");
            var code = new CSharpGenerator(model, "demo", "demo.readwrite").Generate()["model/T.cs"];

            Assert.Contains("public static T StaticParse(ReadBuffer readBuffer)", code);
            Assert.Contains("readBuffer.ReadUshort(\"startingAddress\", 16)", code);
            Assert.Contains("public void Serialize(WriteBuffer writeBuffer)", code);
            Assert.Contains("writeBuffer.WriteUshort(\"startingAddress\", 16, StartingAddress)", code);
            Assert.Contains("public int GetLengthInBits()", code);
        }

        [Fact]
        public void An_implicit_field_is_read_and_discarded_but_written_from_its_formula()
        {
            var model = MspecModelBuilder.Build(@"
[type T
    [implicit uint 8 byteCount 'COUNT(value)']
    [array    byte   value count 'byteCount']
]
");
            var code = new CSharpGenerator(model, "demo", "demo.readwrite").Generate()["model/T.cs"];

            // parse: byteCount read into a local, then used as the array length
            Assert.Contains("var byteCount = readBuffer.ReadByte(\"byteCount\", 8);", code);
            Assert.Contains("readBuffer.ReadByteArrayOfLength(\"value\", (long) (byteCount))", code);
            // serialize: byteCount computed from the array, not stored
            Assert.Contains("writeBuffer.WriteByte(\"byteCount\", 8, (byte) (Value.Length));", code);
            Assert.DoesNotContain("public byte ByteCount", code);
        }

        [Fact]
        public void A_checksum_field_is_validated_after_it_is_read()
        {
            var model = MspecModelBuilder.Build(@"
[type T
    [simple uint 8 payload]
    [checksum uint 8 crc 'payload']
]
");
            var code = new CSharpGenerator(model, "demo", "demo.readwrite").Generate()["model/T.cs"];

            Assert.Contains("var expectedCrc = (byte) (payload);", code);
            Assert.Contains("if (!Equals(crc, expectedCrc))", code);
            Assert.Contains("throw new ParseException", code);
        }

        [Fact]
        public void A_virtual_field_is_available_to_later_parse_fields_and_as_a_computed_property()
        {
            var model = MspecModelBuilder.Build(@"
[type T
    [simple uint 8 payload]
    [virtual uint 8 commandType 'payload + 1']
    [optional uint 8 detail 'commandType == 2']
]
");
            var code = new CSharpGenerator(model, "demo", "demo.readwrite").Generate()["model/T.cs"];

            Assert.Contains("public byte CommandType =>", code);
            Assert.Contains("Payload + 1", code);
            Assert.Contains("var commandType =", code);
            Assert.Contains("payload + 1", code);
            Assert.Contains("if ((commandType == 2))", code);
            Assert.DoesNotContain("byte commandType)", code);
        }

        [Fact]
        public void A_virtual_field_can_drive_a_type_switch()
        {
            var model = MspecModelBuilder.Build(@"
[discriminatedType Parent
    [simple uint 8 payload]
    [virtual uint 8 commandType 'payload + 1']
    [typeSwitch commandType
        ['2' Child
            [simple uint 8 detail]
        ]
    ]
]
");
            var code = new CSharpGenerator(model, "demo", "demo.readwrite").Generate()["model/Parent.cs"];

            Assert.Contains("public byte CommandType =>", code);
            Assert.Contains("var commandType =", code);
            Assert.Contains("if (Equals(commandType, (byte) (2)))", code);
        }

        [Fact]
        public void A_wire_discriminator_a_case_leaves_unpinned_is_kept_and_written_back()
        {
            // Modbus' ModbusPDUError pins errorFlag but not functionFlag. The value
            // the parent read has to survive: a serialized exception response that
            // lost its function code would not match the bytes that were received.
            var model = MspecModelBuilder.Build(@"
[discriminatedType Pdu(bit response)
    [discriminator bit errorFlag]
    [discriminator uint 7 functionFlag]
    [typeSwitch errorFlag,functionFlag
        ['true' PduError
            [simple uint 8 exceptionCode]
        ]
        ['false','0x03' PduRead
            [simple uint 16 startingAddress]
        ]
    ]
]
");
            var files = new CSharpGenerator(model, "demo", "demo.readwrite").Generate();
            var parent = files["model/Pdu.cs"];
            var error = files["model/PduError.cs"];
            var read = files["model/PduRead.cs"];

            // The unpinned discriminator is a stored value, handed down by the parent.
            Assert.Contains("public override byte FunctionFlag { get; }", error);
            Assert.Contains("public PduError(byte exceptionCode, byte functionFlag)", error);
            Assert.Contains("StaticParse(ReadBuffer readBuffer, bool response, byte functionFlag)", error);
            Assert.Contains("return new PduError(exceptionCode, functionFlag);", error);
            Assert.Contains("return PduError.StaticParse(readBuffer, response, functionFlag);", parent);

            // The pinned one stays a constant, and the pinned case needs no extra parameter.
            Assert.Contains("public override bool ErrorFlag => true;", error);
            Assert.Contains("public override byte FunctionFlag => (byte) (0x03);", read);
            Assert.DoesNotContain("functionFlag", read);
            Assert.Contains("return PduRead.StaticParse(readBuffer, response);", parent);
        }

        [Fact]
        public void A_parser_argument_discriminator_a_case_leaves_unpinned_is_not_a_wire_value()
        {
            // `response` is an argument of the parse, not a field read from the wire,
            // so there is nothing to keep: it takes the type's default, as in plc4j.
            var model = MspecModelBuilder.Build(@"
[discriminatedType Pdu(bit response)
    [discriminator uint 8 functionFlag]
    [typeSwitch functionFlag,response
        ['0x01' PduA
            [simple uint 8 a]
        ]
    ]
]
");
            var code = new CSharpGenerator(model, "demo", "demo.readwrite").Generate()["model/PduA.cs"];

            Assert.Contains("public override bool Response => default(bool);", code);
            // Nothing was added to the constructor or to StaticParse.
            Assert.Contains("public PduA(byte a)", code);
            Assert.Contains("public static new PduA StaticParse(ReadBuffer readBuffer, bool response)", code);
        }

        [Fact]
        public void Enum_accessors_deduplicate_duplicate_underlying_values()
        {
            var model = MspecModelBuilder.Build(@"
[enum uint 8 TransportSize(uint 8 code)
    ['0x1C' COUNTER ['1']]
    ['0x1C' DATE_AND_TIME ['2']]
]
");
            var code = new CSharpGenerator(model, "demo", "demo.readwrite").Generate()["model/TransportSize.cs"];

            Assert.Single(System.Text.RegularExpressions.Regex.Matches(
                code, "TransportSize\\.(COUNTER|DATE_AND_TIME) =>").Cast<System.Text.RegularExpressions.Match>());
        }

        [Fact]
        public void An_optional_field_is_nullable_and_conditional()
        {
            var model = MspecModelBuilder.Build(@"
[type T
    [simple   uint 16 dataLength]
    [optional uint 8  extra 'dataLength >= 12']
]
");
            var code = new CSharpGenerator(model, "demo", "demo.readwrite").Generate()["model/T.cs"];

            Assert.Contains("public byte? Extra { get; }", code);
            // parse: only read when the condition holds
            Assert.Contains("byte? extra = null;", code);
            Assert.Contains("if ((dataLength >= 12))", code);
            // serialize / length: guarded by the null check
            Assert.Contains("if (Extra != null)", code);
            Assert.Contains("(Extra != null ? 8 : 0)", code);
        }

        [Fact]
        public void A_padding_field_loops_the_repeat_count()
        {
            var model = MspecModelBuilder.Build(
                "[type T [simple uint 8 n] [padding uint 8 pad '0x00' 'n % 2']]");
            var code = new CSharpGenerator(model, "demo", "demo.readwrite").Generate()["model/T.cs"];

            Assert.Contains("var _timesPadding = (int) ((n % 2));", code);
            Assert.Contains("while (_timesPadding-- > 0)", code);
        }

        [Fact]
        public void A_length_array_fails_on_an_element_that_does_not_advance_the_position()
        {
            // An element made only of optional fields can parse without reading a byte; the
            // length loop would then read it again and again.
            var model = MspecModelBuilder.Build(@"
[type E
    [optional uint 8 value 'false']
]
[type T
    [simple uint 8 len]
    [array E items length 'len']
]
");
            var code = new CSharpGenerator(model, "demo", "demo.readwrite").Generate()["model/T.cs"];

            Assert.Contains("var _itemsEnd = readBuffer.GetEndPosOfLength(\"items\", (long) (len));", code);
            Assert.Contains("while (readBuffer.GetPos() < _itemsEnd)", code);
            Assert.Contains("var _itemsBefore = readBuffer.GetPos();", code);
            Assert.Contains("readBuffer.EnsureAdvanced(_itemsBefore, \"items\", items.Count - 1);", code);
        }

        [Fact]
        public void A_count_array_takes_its_count_through_the_read_buffer_check()
        {
            var model = MspecModelBuilder.Build(@"
[type E
    [simple uint 8 value]
]
[type T
    [simple uint 32 n]
    [array uint 16 words count 'n']
    [array E items count 'n - 1']
]
");
            var code = new CSharpGenerator(model, "demo", "demo.readwrite").Generate()["model/T.cs"];

            // A simple element checks the count against its own width, a complex one against one bit.
            Assert.Contains("var _wordsCnt = readBuffer.GetCount(\"words\", (long) (n), 16);", code);
            Assert.Contains("var _itemsCnt = readBuffer.GetCount(\"items\", (long) ((n - 1)), 1);", code);
            Assert.DoesNotContain("Cnt = (int)", code);
        }

        [Fact]
        public void A_dataIo_list_case_takes_its_count_through_the_read_buffer_check()
        {
            var model = MspecModelBuilder.Build(@"
[dataIo DataItem(uint 8 kind, uint 16 numberOfValues)
    [typeSwitch kind
        ['1' List
            [array uint 16 value count 'numberOfValues']
        ]
    ]
]
");
            var code = new CSharpGenerator(model, "demo", "demo.readwrite").Generate()["model/DataItem.cs"];

            Assert.Contains("var _valueCnt = readBuffer.GetCount(\"value\", (long) (numberOfValues), 16);", code);
            Assert.Contains("for (var _i = 0; _i < _valueCnt; _i++)", code);
        }

        [Fact]
        public void A_vstring_field_uses_its_run_time_length_expression()
        {
            var model = MspecModelBuilder.Build(@"
[type T
    [simple uint 16 len]
    [simple vstring 'len * 8' text stringEncoding='""UTF8""']
]
");
            var code = new CSharpGenerator(model, "demo", "demo.readwrite").Generate()["model/T.cs"];

            Assert.Contains("public string Text { get; }", code);
            Assert.Contains("readBuffer.ReadStringOfLength(\"text\", (long) ((len * 8)), System.Text.Encoding.UTF8)", code);
            Assert.Contains("writeBuffer.WriteString(\"text\", (int) ((Len * 8)), \"UTF8\", Text)", code);
            Assert.Contains("lengthInBits += ((Len * 8));", code);
        }

        [Fact]
        public void The_real_modbus_mspec_generates_without_throwing()
        {
            // Fail loud rather than passing vacuously outside the repo layout.
            var repoRoot = RepoPaths.FindRepoRoot();
            Assert.NotNull(repoRoot);
            var mspec = Path.Combine(repoRoot!,
                "protocols", "modbus", "src", "main", "resources",
                "protocols", "modbus", "modbus.mspec");

            var model = MspecModelBuilder.BuildFile(mspec);
            var files = new CSharpGenerator(
                model, "modbus", "org.apache.plc4net.drivers.modbus.readwrite").Generate();

            Assert.True(model.Types.Count > 40);
            Assert.Contains("model/ModbusADU.cs", files.Keys);
            Assert.Contains("model/ModbusPDU.cs", files.Keys);
            Assert.All(files.Values, src => Assert.Contains("DO NOT EDIT", src));
        }

        // ── dataIo struct cases (KnxDatapoint / KnxProperty) ────

        [Fact]
        public void A_dataIo_struct_case_bundles_its_fields_into_a_PlcStruct()
        {
            var model = MspecModelBuilder.Build(@"
[dataIo Composite(vstring kind)
    [typeSwitch kind
        ['SWITCH' Struct
            [reserved uint 6 '0x00']
            [simple   bit    control]
            [simple   bit    onOff  ]
        ]
    ]
]
");
            var code = new CSharpGenerator(model, "demo", "demo.readwrite").Generate()["model/Composite.cs"];

            Assert.DoesNotContain("NotImplementedException", code);
            Assert.Contains("var _map = new System.Collections.Generic.Dictionary<string, IPlcValue>();", code);
            Assert.Contains("_map[\"control\"] = new PlcBOOL((bool) control);", code);
            Assert.Contains("_map[\"onOff\"] = new PlcBOOL((bool) onOff);", code);
            Assert.Contains("return new PlcStruct(_map);", code);
            // serialize reads each field back off the struct
            Assert.Contains("_value.GetValue(\"control\")!.GetBool()", code);
        }

        [Fact]
        public void A_dataIo_struct_case_with_a_byte_array_uses_PlcRawByteArray()
        {
            var model = MspecModelBuilder.Build(@"
[dataIo Composite(vstring kind)
    [typeSwitch kind
        ['POLL' Struct
            [array    byte   groupAddress count '2']
            [simple   bit    disable          ]
            [reserved uint 3 '0x00'            ]
            [simple   uint 4 pollingSoftNr     ]
        ]
    ]
]
");
            var code = new CSharpGenerator(model, "demo", "demo.readwrite").Generate()["model/Composite.cs"];

            Assert.DoesNotContain("NotImplementedException", code);
            Assert.Contains("readBuffer.ReadByteArrayOfLength(\"groupAddress\", (long) (2))", code);
            Assert.Contains("_map[\"groupAddress\"] = new PlcRawByteArray(groupAddress);", code);
            Assert.Contains("writeBuffer.WriteByteArray(\"groupAddress\", _value.GetValue(\"groupAddress\")!.GetRaw())", code);
            Assert.Contains("lengthInBits += ((2) * 8);", code);
        }

        [Fact]
        public void A_dataIo_case_with_no_discriminator_is_the_else_branch()
        {
            // KnxProperty ends with a `[* … List]` catch-all; emitting it as
            // `else if (true)` left an unreachable fallback return (CS0162).
            var model = MspecModelBuilder.Build(@"
[dataIo Prop(KnxT kind, uint 8 len)
    [typeSwitch kind
        ['A' USINT
            [simple uint 8 value]
        ]
        [       List
            [array byte value count 'len']
        ]
    ]
]
[enum uint 8 KnxT ['1' A]]
");
            var code = new CSharpGenerator(model, "demo", "demo.readwrite").Generate()["model/Prop.cs"];

            Assert.Contains("else\n", code.Replace("\r\n", "\n"));
            Assert.DoesNotContain("else if (true)", code);
            // the fallback return is only for a chain that can fall through
            var parseBody = code.Split("StaticSerialize")[0];
            Assert.DoesNotContain("return new PlcNULL();", parseBody);
        }

        [Fact]
        public void An_external_enum_is_left_to_the_SPI()
        {
            var model = MspecModelBuilder.Build(@"
[enum PlcValueType external='true']
[enum uint 8 E(PlcValueType t) ['1' A ['BOOL']]]
");
            var files = new CSharpGenerator(model, "demo", "demo.readwrite").Generate();

            Assert.DoesNotContain("model/PlcValueType.cs", files.Keys);
            // and no accessor that would return the type we cannot see
            Assert.DoesNotContain("GetT(this E value)", files["model/E.cs"]);
        }

        [Fact]
        public void A_hyphenated_enum_id_round_trips_as_a_string_literal()
        {
            // 'DPST-1-1' lexes as `DPST - 1 - 1`; a string-typed parameter can
            // only mean the literal text.
            var model = MspecModelBuilder.Build(@"
[enum uint 16 DptId(vstring id, string 8 code) ['1' FIRST ['DPST-1-1', '409']]]
");
            var code = new CSharpGenerator(model, "demo", "demo.readwrite").Generate()["model/DptId.cs"];

            Assert.Contains("\"DPST-1-1\"", code);
            Assert.DoesNotContain("DPST - 1", code);
            // a bare number for a string parameter is the literal too
            Assert.Contains("\"409\"", code);
        }

        [Fact]
        public void The_real_knx_mspec_fails_loudly_for_an_unsupported_dataIo_shape()
        {
            // Fail loud rather than passing vacuously outside the repo layout.
            var repoRoot = RepoPaths.FindRepoRoot();
            Assert.NotNull(repoRoot);
            var knxDir = Path.Combine(repoRoot!,
                "protocols", "knxnetip", "src", "main");
            var model = MspecModelBuilder.BuildFiles(
                Directory.GetFiles(Path.Combine(knxDir, "resources", "protocols", "knxnetip"), "*.mspec")
                    .Concat(Directory.GetFiles(Path.Combine(knxDir, "generated", "protocols", "knxnetip"), "*.mspec"))
                    .ToArray());
            var ex = Assert.Throws<System.NotSupportedException>(() => new CSharpGenerator(
                model, "knxnetip", "org.apache.plc4net.drivers.knxnetip.readwrite").Generate());

            Assert.Contains("KnxDatapoint", ex.Message);
            Assert.Contains("TIME", ex.Message);
        }

        [Fact]
        public void The_real_s7_mspec_fails_loudly_unless_its_static_calls_are_declared_manual()
        {
            var repoRoot = RepoPaths.FindRepoRoot();
            Assert.NotNull(repoRoot);
            var model = MspecModelBuilder.BuildFiles(Path.Combine(repoRoot!,
                "protocols", "s7", "src", "main", "resources", "protocols", "s7", "s7.mspec"));
            var ex = Assert.Throws<System.NotSupportedException>(() => new CSharpGenerator(
                model, "s7", "org.apache.plc4net.drivers.s7.readwrite").Generate());

            Assert.Contains("STATIC_CALL", ex.Message);
            Assert.Contains("EventItemLength", ex.Message);
            Assert.Contains("--manual-static-calls", ex.Message);
        }

        [Fact]
        public void With_manual_static_calls_the_real_s7_mspec_generates_and_leaves_the_functions_to_hand_written_code()
        {
            var repoRoot = RepoPaths.FindRepoRoot();
            Assert.NotNull(repoRoot);
            var model = MspecModelBuilder.BuildFiles(Path.Combine(repoRoot!,
                "protocols", "s7", "src", "main", "resources", "protocols", "s7", "s7.mspec"));

            var files = new CSharpGenerator(
                model, "s7", "org.apache.plc4net.drivers.s7.readwrite", manualStaticCalls: true).Generate();

            Assert.Contains("return new PlcWSTRING(value);", files["model/DataItem.cs"]);
            Assert.Contains("return new PlcSTRING(value);", files["model/DataItem.cs"]);

            // The call is generated as the mspec writes it ...
            Assert.Contains(
                "S7StaticHelper.EventItemLength(readBuffer, valueLength)", files["model/AssociatedValueType.cs"]);
            // ... and the generated half of the helper does not declare the function.
            Assert.DoesNotContain("EventItemLength", files["model/S7StaticHelper.cs"]);
        }

        [Fact]
        public void A_manual_static_call_is_called_as_written_and_not_declared_by_the_generated_helper()
        {
            const string Mspec = @"
[type Packet
    [manual uint 8 value 'STATIC_CALL(""readValue"", readBuffer)' 'STATIC_CALL(""writeValue"", writeBuffer, value)' '1']
]
";

            var ex = Assert.Throws<System.NotSupportedException>(
                () => new CSharpGenerator(MspecModelBuilder.Build(Mspec), "demo", "demo.readwrite").Generate());
            Assert.Contains("ReadValue", ex.Message);

            var files = new CSharpGenerator(
                MspecModelBuilder.Build(Mspec), "demo", "demo.readwrite", manualStaticCalls: true).Generate();
            var packet = files["model/Packet.cs"];
            Assert.Contains("DemoStaticHelper.ReadValue(readBuffer)", packet);
            Assert.Contains("DemoStaticHelper.WriteValue(writeBuffer,", packet);
            Assert.DoesNotContain("ReadValue", files["model/DemoStaticHelper.cs"]);
            Assert.DoesNotContain("WriteValue", files["model/DemoStaticHelper.cs"]);
        }

        [Fact]
        public void Manual_static_calls_change_nothing_for_a_protocol_whose_calls_are_all_generated()
        {
            var repoRoot = RepoPaths.FindRepoRoot();
            Assert.NotNull(repoRoot);
            var mspec = Path.Combine(repoRoot!, "protocols", "modbus", "src", "main", "resources",
                "protocols", "modbus", "modbus.mspec");
            const string Namespace = "org.apache.plc4net.drivers.modbus.readwrite";

            var without = new CSharpGenerator(MspecModelBuilder.BuildFile(mspec), "modbus", Namespace).Generate();
            var with = new CSharpGenerator(
                MspecModelBuilder.BuildFile(mspec), "modbus", Namespace, manualStaticCalls: true).Generate();

            Assert.Equal(without.Keys.OrderBy(k => k, StringComparer.Ordinal), with.Keys.OrderBy(k => k, StringComparer.Ordinal));
            foreach (var (path, source) in without)
            {
                Assert.True(source == with[path], $"{path} differs");
            }
        }

        [Fact]
        public void A_little_endian_byte_order_generates_a_push_pop_wrapped_parse_and_serialize()
        {
            var model = MspecModelBuilder.Build(@"
[type LePacket byteOrder='""LITTLE_ENDIAN""'
    [simple uint 16 a]
]
");
            var code = new CSharpGenerator(model, "le", "le.readwrite").Generate()["model/LePacket.cs"];

            Assert.Contains(
                "readBuffer.PushByteOrder(org.apache.plc4net.spi.generation.ByteOrder.LITTLE_ENDIAN);", code);
            Assert.Contains("readBuffer.PopByteOrder();", code);
            Assert.Contains(
                "writeBuffer.PushByteOrder(org.apache.plc4net.spi.generation.ByteOrder.LITTLE_ENDIAN);", code);
            Assert.Contains("writeBuffer.PopByteOrder();", code);
            // GetLengthInBits is pure field-width arithmetic - byte order never
            // reaches a buffer there, so it gets no wrapper.
            Assert.DoesNotContain("PushByteOrder", code.Substring(code.IndexOf("GetLengthInBits")));
        }

        [Fact]
        public async System.Threading.Tasks.Task A_generated_little_endian_float_model_reads_and_writes_fixed_wire_bytes()
        {
            var repoRoot = RepoPaths.FindRepoRoot();
            Assert.NotNull(repoRoot);
            var model = MspecModelBuilder.Build(@"
[type FloatPacket byteOrder='""LITTLE_ENDIAN""'
    [simple float 32 singleValue]
    [simple float 64 doubleValue]
]
");
            var files = new CSharpGenerator(model, "lefloat", "lefloat.readwrite").Generate();
            var temp = Path.Combine(Path.GetTempPath(), "plc4net-float-model-" + Guid.NewGuid().ToString("N"));
            try
            {
                foreach (var (relativePath, source) in files)
                {
                    var target = Path.Combine(temp, relativePath);
                    Directory.CreateDirectory(Path.GetDirectoryName(target)!);
                    File.WriteAllText(target, source);
                }
                var spiProject = Path.Combine(repoRoot!, "plc4net", "spi", "spi.csproj");
                File.WriteAllText(Path.Combine(temp, "generated.csproj"),
                    "<Project Sdk=\"Microsoft.NET.Sdk\"><PropertyGroup><TargetFramework>net8.0</TargetFramework>"
                    + "<OutputType>Exe</OutputType><Nullable>enable</Nullable></PropertyGroup><ItemGroup>"
                    + $"<ProjectReference Include=\"{SecurityElement.Escape(spiProject)}\" />"
                    + "</ItemGroup></Project>");
                File.WriteAllText(Path.Combine(temp, "Program.cs"), """
                    using System;
                    using System.Linq;
                    using lefloat.readwrite.model;
                    using org.apache.plc4net.spi.generation;

                    var wire = Convert.FromHexString("0000C03F00000000000036C0");
                    var packet = new FloatPacket(1.5f, -22.0d);
                    var writer = new WriteBuffer();
                    packet.Serialize(writer);
                    if (!writer.GetBytes().SequenceEqual(wire) || writer.GetPos() != 96 || packet.GetLengthInBits() != 96)
                        throw new Exception("Generated little-endian serialization differs from the fixed wire vector.");
                    // The generated serializer must restore the caller's default byte order.
                    writer.WriteFloat("tail", 32, 1.5f);
                    if (!writer.GetBytes().SequenceEqual(wire.Concat(Convert.FromHexString("3FC00000"))))
                        throw new Exception("Generated serializer did not restore byte order.");
                    var reader = new ReadBuffer(wire.Concat(Convert.FromHexString("3FC00000")).ToArray());
                    var parsed = FloatPacket.StaticParse(reader);
                    if (parsed.SingleValue != 1.5f || parsed.DoubleValue != -22.0d || reader.GetPos() != 96)
                        throw new Exception("Generated little-endian parser differs from the fixed wire vector.");
                    if (reader.ReadFloat("tail", 32) != 1.5f || reader.GetPos() != 128)
                        throw new Exception("Generated parser did not restore byte order.");
                    Console.WriteLine("Generated floating-point model verified.");
                    """);
                var start = new ProcessStartInfo("dotnet")
                {
                    WorkingDirectory = temp,
                    UseShellExecute = false,
                    RedirectStandardOutput = true,
                    RedirectStandardError = true,
                };
                foreach (var argument in new[] { "run", "--project", "generated.csproj", "--configuration", "Release", "--property:RestoreIgnoreFailedSources=true" })
                {
                    start.ArgumentList.Add(argument);
                }
                using var process = Process.Start(start)!;
                var stdout = process.StandardOutput.ReadToEndAsync();
                var stderr = process.StandardError.ReadToEndAsync();
                var exit = process.WaitForExitAsync();
                if (await System.Threading.Tasks.Task.WhenAny(exit, System.Threading.Tasks.Task.Delay(60000)) != exit)
                {
                    process.Kill(entireProcessTree: true);
                    await exit;
                    Assert.Fail("Timed out running the generated floating-point model.");
                }
                var output = await stdout;
                var errors = await stderr;
                Assert.True(process.ExitCode == 0, output + errors);
                Assert.Contains("Generated floating-point model verified.", output);
            }
            finally
            {
                if (Directory.Exists(temp))
                {
                    Directory.Delete(temp, recursive: true);
                }
            }
        }

        [Fact]
        public void An_unrecognized_byte_order_is_still_rejected()
        {
            var model = MspecModelBuilder.Build(@"
[type MePacket byteOrder='""MIDDLE_ENDIAN""'
    [simple uint 16 a]
]
");
            var ex = Assert.Throws<System.NotSupportedException>(
                () => new CSharpGenerator(model, "me", "me.readwrite").Generate());
            Assert.Contains("MePacket", ex.Message);
            Assert.Contains("MIDDLE_ENDIAN", ex.Message);
        }

        [Fact]
        public void A_discriminated_childs_own_parse_does_not_repeat_the_byte_order_push()
        {
            // Mirrors SlmpMessage / SlmpRequestFrame3E: only the declaring
            // parent pushes LITTLE_ENDIAN; the child inherits it from the same
            // buffer and never pushes its own.
            var model = MspecModelBuilder.Build(@"
[discriminatedType LeMessage byteOrder='""LITTLE_ENDIAN""'
    [discriminator uint 8 kind]
    [typeSwitch kind
        ['0x01' LeChild
            [simple uint 16 a]
        ]
    ]
]
");
            var files = new CSharpGenerator(model, "le", "le.readwrite").Generate();

            Assert.Contains("PushByteOrder", files["model/LeMessage.cs"]);
            Assert.DoesNotContain("PushByteOrder", files["model/LeChild.cs"]);
            Assert.DoesNotContain("PopByteOrder", files["model/LeChild.cs"]);
        }

        [Fact]
        public void The_real_slmp_mspec_generates_without_throwing()
        {
            // Fail loud rather than passing vacuously outside the repo layout.
            var repoRoot = RepoPaths.FindRepoRoot();
            Assert.NotNull(repoRoot);
            var mspec = Path.Combine(repoRoot!,
                "protocols", "slmp", "src", "main", "resources",
                "protocols", "slmp", "slmp.mspec");

            var model = MspecModelBuilder.BuildFile(mspec);
            var files = new CSharpGenerator(
                model, "slmp", "org.apache.plc4net.drivers.slmp.readwrite").Generate();

            Assert.Contains("model/SlmpMessage.cs", files.Keys);
            Assert.Contains("model/SlmpRequestFrame3E.cs", files.Keys);
            Assert.Contains("model/SlmpDeviceCode.cs", files.Keys);
            Assert.Contains("PushByteOrder", files["model/SlmpMessage.cs"]);
            Assert.DoesNotContain("PushByteOrder", files["model/SlmpRequestFrame3E.cs"]);
            Assert.All(files.Values, src => Assert.Contains("DO NOT EDIT", src));
        }

        [Fact]
        public void A_terminated_array_is_rejected_instead_of_being_emitted_as_a_count_array()
        {
            var model = MspecModelBuilder.Build(@"
[type Packet
    [array byte payload terminated 'false']
]
");

            var ex = Assert.Throws<System.NotSupportedException>(
                () => new CSharpGenerator(model, "demo", "demo.readwrite").Generate());

            Assert.Contains("terminated array", ex.Message);
            Assert.Contains("payload", ex.Message);
        }

        [Fact]
        public void A_byte_array_with_a_byte_length_uses_the_buffer_bulk_read()
        {
            var model = MspecModelBuilder.Build(@"
[type Packet
    [simple uint 8 length]
    [array byte payload length 'length']
]
");

            var code = new CSharpGenerator(model, "demo", "demo.readwrite")
                .Generate()["model/Packet.cs"];

            Assert.Contains("readBuffer.ReadByteArrayOfLength(\"payload\", (long) (length))", code);
            Assert.DoesNotContain("new byte[]()", code);
            Assert.DoesNotContain("payload.Add", code);
        }

        [Fact]
        public void A_validation_field_ends_the_parse_in_a_parse_exception()
        {
            var model = MspecModelBuilder.Build(@"
[type T
    [simple uint 8 count]
    [validation 'count > 0' ""count must be positive""]
    [array uint 8 items count 'count']
]
");
            var code = new CSharpGenerator(model, "demo", "demo.readwrite").Generate()["model/T.cs"];

            Assert.Contains("if (!((count > 0)))", code);
            Assert.Contains("throw new ParseException(\"count must be positive\");", code);
            Assert.True(code.IndexOf("throw new ParseException", System.StringComparison.Ordinal)
                        < code.IndexOf("var items", System.StringComparison.Ordinal));
        }

        [Fact]
        public void A_validation_field_that_should_not_fail_is_rejected_before_source_is_emitted()
        {
            // shouldFail=false asks an enclosing optional field to rewind, which the generated
            // parsers cannot do.
            var model = MspecModelBuilder.Build(@"
[type T
    [simple uint 8 count]
    [validation 'count > 0' ""count must be positive"" shouldFail=false]
]
");

            var ex = Assert.Throws<System.NotSupportedException>(
                () => new CSharpGenerator(model, "demo", "demo.readwrite").Generate());

            Assert.Contains("validation", ex.Message);
        }

        [Fact]
        public void An_unknown_mspec_field_is_rejected_before_source_is_emitted()
        {
            var model = MspecModelBuilder.Build(@"
[type Packet
    [peek uint 8 marker]
]
");

            var ex = Assert.Throws<System.NotSupportedException>(
                () => new CSharpGenerator(model, "demo", "demo.readwrite").Generate());

            Assert.Contains("unsupported mspec field", ex.Message);
            Assert.Contains("peek", ex.Message);
        }

        [Fact]
        public void Modbus_crc_and_lrc_helpers_are_generated_as_real_implementations()
        {
            var repoRoot = RepoPaths.FindRepoRoot();
            Assert.NotNull(repoRoot);
            var mspec = Path.Combine(repoRoot!, "protocols", "modbus", "src", "main", "resources",
                "protocols", "modbus", "modbus.mspec");

            var files = new CSharpGenerator(MspecModelBuilder.BuildFile(mspec), "modbus",
                "org.apache.plc4net.drivers.modbus.readwrite").Generate();
            var helper = files["model/ModbusStaticHelper.cs"];

            Assert.Contains("public static ushort RtuCrcCheck(byte address, IMessage pdu)", helper);
            Assert.Contains("public static ushort AsciiLrcCheck(byte address, IMessage pdu)", helper);
            Assert.DoesNotContain("NotImplementedException", helper);
        }

        [Fact]
        public async System.Threading.Tasks.Task A_generated_modbus_model_compiles_against_the_plc4net_spi()
        {
            var repoRoot = RepoPaths.FindRepoRoot();
            Assert.NotNull(repoRoot);
            var mspec = Path.Combine(repoRoot!, "protocols", "modbus", "src", "main", "resources",
                "protocols", "modbus", "modbus.mspec");
            var files = new CSharpGenerator(MspecModelBuilder.BuildFile(mspec), "modbus",
                "org.apache.plc4net.drivers.modbus.readwrite").Generate();
            var temp = Path.Combine(Path.GetTempPath(), "plc4net-codegen-" + Guid.NewGuid().ToString("N"));

            try
            {
                foreach (var (relativePath, source) in files)
                {
                    var target = Path.Combine(temp, relativePath);
                    Directory.CreateDirectory(Path.GetDirectoryName(target)!);
                    File.WriteAllText(target, source);
                }
                var spiProject = Path.Combine(repoRoot!, "plc4net", "spi", "spi.csproj");
                File.WriteAllText(Path.Combine(temp, "generated.csproj"),
                    "<Project Sdk=\"Microsoft.NET.Sdk\"><PropertyGroup><TargetFramework>net8.0</TargetFramework>"
                    + "<ImplicitUsings>disable</ImplicitUsings><Nullable>enable</Nullable></PropertyGroup><ItemGroup>"
                    + $"<ProjectReference Include=\"{SecurityElement.Escape(spiProject)}\" />"
                    + "</ItemGroup></Project>");

                var start = new ProcessStartInfo("dotnet", "build generated.csproj --ignore-failed-sources --nologo")
                {
                    WorkingDirectory = temp,
                    UseShellExecute = false,
                };
                using var process = Process.Start(start)!;
                var exit = process.WaitForExitAsync();
                if (await System.Threading.Tasks.Task.WhenAny(exit, System.Threading.Tasks.Task.Delay(60000)) != exit)
                {
                    process.Kill(entireProcessTree: true);
                    await exit;
                    Assert.Fail("Timed out compiling the generated Modbus model.");
                }
                Assert.True(process.ExitCode == 0, "Compiling the generated Modbus model failed.");
            }
            finally
            {
                if (Directory.Exists(temp))
                {
                    Directory.Delete(temp, recursive: true);
                }
            }
        }

        [Fact]
        public void An_enum_field_keyed_on_a_missing_accessor_is_rejected()
        {
            var model = MspecModelBuilder.Build(@"
[enum uint 8 E (uint 8 code)
    ['1' A ['1']]
]
[type T
    [enum E f missingKey]
]
");
            var ex = Assert.Throws<System.InvalidOperationException>(
                () => new CSharpGenerator(model, "t", "t.readwrite").Generate());
            Assert.Contains("missingKey", ex.Message);
        }

        [Fact]
        public void Duplicate_type_names_fail_instead_of_silently_overwriting()
        {
            var ex = Assert.Throws<System.InvalidOperationException>(() => MspecModelBuilder.Build(@"
[type Item
    [simple uint 8 a]
]
[type Item
    [simple uint 16 b]
]
"));
            Assert.Contains("Item", ex.Message);
        }

        [Fact]
        public void An_unparseable_expression_is_reported_in_diagnostics()
        {
            var model = MspecModelBuilder.Build(@"
[type T
    [array byte data count '10x']
]
");
            Assert.Contains(model.Diagnostics, d => d.Contains("10x"));
        }
    }
}

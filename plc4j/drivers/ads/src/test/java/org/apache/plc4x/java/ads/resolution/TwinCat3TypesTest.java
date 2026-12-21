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
package org.apache.plc4x.java.ads.resolution;

import org.apache.plc4x.java.ads.readwrite.AdsDataTypeTableEntry;
import org.apache.plc4x.java.ads.readwrite.AdsSymbolTableEntry;
import org.apache.plc4x.java.ads.tag.SymbolicAdsTag;
import org.apache.plc4x.java.api.types.PlcValueType;
import org.apache.plc4x.java.api.value.PlcValue;
import org.apache.plc4x.java.spi.buffers.api.WithOption;
import org.apache.plc4x.java.spi.buffers.bytebased.ReadBufferByteBased;
import org.apache.plc4x.java.spi.buffers.bytebased.WithByteBasedOption;
import org.apache.plc4x.java.spi.buffers.bytebased.WriteBufferByteBased;
import org.apache.plc4x.java.spi.values.PlcINT;
import org.apache.plc4x.java.spi.values.PlcLINT;
import org.apache.plc4x.java.spi.values.PlcSTRING;
import org.junit.jupiter.api.Test;
import org.junit.jupiter.params.ParameterizedTest;
import org.junit.jupiter.params.provider.CsvSource;

import java.math.BigInteger;
import java.nio.charset.StandardCharsets;
import java.util.Arrays;
import java.util.HashMap;
import java.util.HexFormat;
import java.util.List;
import java.util.Map;

import static org.apache.plc4x.java.ads.resolution.AdsTableFixtures.field;
import static org.apache.plc4x.java.ads.resolution.AdsTableFixtures.struct;
import static org.apache.plc4x.java.ads.resolution.AdsTableFixtures.symbol;
import static org.junit.jupiter.api.Assertions.assertArrayEquals;
import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertFalse;
import static org.junit.jupiter.api.Assertions.assertNotNull;
import static org.junit.jupiter.api.Assertions.assertNull;
import static org.junit.jupiter.api.Assertions.assertTrue;

/**
 * Reads values of the kinds of types a TwinCAT 3 program declares, from data type table entries
 * recorded on a device.
 *
 * <p>The entries were uploaded from a TwinCAT 3 user mode runtime (3.1.4026, AMS port 851) with
 * 0xF00E and are kept byte for byte as the device answered; only the 33 entries the tests use
 * were cut out of the table, each one whole. The program on it is the test program of ads-client
 * (https://github.com/jisotalo/ads-client-test-plc-project, MIT License, Copyright (c) 2022 Jussi
 * Isotalo), which declares one of each kind of type TwinCAT has. Beckhoff's own library types
 * (Tc2_System.T_MaxString, PVOID, ...) are in it as the runtime declared them. The Go driver's
 * tests use the same entries.</p>
 *
 * <p>What they carry is the reason for these tests: most types a program declares are not named
 * after a primitive. E_Enum is an enum based on INT, "INT (-4095..4095)" a subrange of INT,
 * HRESULT and T_MaxString aliases of DINT and STRING(255), CLSID an alias of the struct GUID;
 * their main name is their own, and the type that is stored is in the secondary name.</p>
 */
class TwinCat3TypesTest {

    /** 33 entries of the 0xF00E answer. */
    private static final String TWINCAT3_DATA_TYPES =
        "700000000100000000000000000000000100000000000000210000008110000004000400000000000000424f4f4c0042" +
        "59544500009519071800000000000000000000003002000f01446973706c61794d696e56616c75650030000f01446973" +
        "706c61794d617856616c7565003100007000000001000000000000000000000001000000000000001100000081100000" +
        "04000000000000000000425954450000009519071800000000000000000000000102000f01446973706c61794d696e56" +
        "616c75650030000f04446973706c61794d617856616c7565002378666600000070000000010000000000000000000000" +
        "0200000000000000120000008110000004000000000000000000574f5244000000951907180000000000000000000000" +
        "0402000f01446973706c61794d696e56616c75650030000f06446973706c61794d617856616c75650023786666666600" +
        "78000000010000000000000000000000040000000000000013000000811000000500000000000000000044574f524400" +
        "00009519071800000000000000000000000702000f01446973706c61794d696e56616c75650030000f0a446973706c61" +
        "794d617856616c7565002378666666666666666600000000780000000100000000000000000000000200000000000000" +
        "020000008110000003000000000000000000494e540000009519071800000000000000000000000602000f0644697370" +
        "6c61794d696e56616c756500237838303030000f06446973706c61794d617856616c7565002378376666660000000000" +
        "80000000010000000000000000000000040000000000000003000000811000000400000000000000000044494e540000" +
        "009519071800000000000000000000000902000f0a446973706c61794d696e56616c7565002378383030303030303000" +
        "0f0a446973706c61794d617856616c756500237837666666666666660000000090000000010000000000000000000000" +
        "08000000000000001400000081100000040000000000000000004c494e54000000951907180000000000000000000000" +
        "0c02000f12446973706c61794d696e56616c756500237838303030303030303030303030303030000f12446973706c61" +
        "794d617856616c7565002378376666666666666666666666666666660000000078000000010000000000000000000000" +
        "04000000000000001300000081100000050000000000000000005544494e540000009519071800000000000000000000" +
        "000802000f01446973706c61794d696e56616c75650030000f0a446973706c61794d617856616c756500237866666666" +
        "666666660000000078000000010000000000000000000000040000000000000004000000811020000400000000000000" +
        "00005245414c0000009519071800000000000000000000000d02000f06446973706c61794d696e56616c7565002d3130" +
        "303030000f05446973706c61794d617856616c7565003130303030000000000040000000010000000000000000000000" +
        "040000000000000013000000810000000200000000000000000044540000009519071800000000000000000000004c00" +
        "4800000001000000000000000000000008000000000000001500000081000000050000000000000000004c54494d4500" +
        "00009519071800000000000000000000004e000000000000480000000100000000000000000000005100000000000000" +
        "1e000000810000000a000000000000000000535452494e47283830290000009519071800000000000000010000005000" +
        "4800000001000000000000000000000000010000000000001e000000810000000b000000000000000000535452494e47" +
        "2832353529000000951907180000000000000001000000ffd00000000100000000000000000000000200000000000000" +
        "020000008130000006000300140000000000455f456e756d00494e54007b617474726962757465202773747269637427" +
        "7d0082ed13a5e544fe3f784357368b8b133202000e007175616c69666965645f6f6e6c7900001f0067656e6572617465" +
        "5f696d706c696369745f696e69745f66756e6374696f6e000005000844697361626c6564000000085374617274696e67" +
        "0032000752756e6e696e670064000853746f7070696e6700c80007556e6b6e6f776e009dff000000d000000001000000" +
        "0000000000000000080000000000000014000000813000000a000400140000000000455f4c696e74456e756d004c494e" +
        "54007b6174747269627574652027737472696374277d0058588daa12877df9b7c1fe1c80ebb0f302000e007175616c69" +
        "666965645f6f6e6c7900001f0067656e65726174655f696d706c696369745f696e69745f66756e6374696f6e00000300" +
        "084e65676174697665000000000000000080045a65726f00000000000000000008506f73697469766500ffffffffffff" +
        "ff7f00000000000080000000010000000000000000000000020000000000000002000000811000001100030000000000" +
        "0000494e5420282d343039352e2e343039352900494e540000791599427c9a371c3cf7e26fe7b51a3702000b054c6f77" +
        "6572426f72646572002d34303935000b045570706572426f726465720034303935000000000000004800000001000000" +
        "0000000000000000040000000000000041000000810000000700040000000000000048524553554c540044494e540000" +
        "951907180000000000000000000000195800000001000000000000000000000004000000000000001300000081100000" +
        "050005000000000000004f54434944005544494e5400009519071800000000000000000000000f010005004f54434944" +
        "0000000000000000a800000001000000000000000000000000010000000000001e0000008100000016000b0049000000" +
        "00005463325f53797374656d2e545f4d6178537472696e6700535452494e47283235352900205477696e43415420504c" +
        "4320737472696e67206f66206d61782e206c656e677468206f6620323535206279746573202b20312062797465206e75" +
        "6c6c2064656c696d697465722e2000a47e93caa00d40240362eb5a61325e1a0068000000010000000000000000000000" +
        "080000000000000041000000810080001b001000000000000000504f494e54455220544f2053545f5374616e64617264" +
        "54797065730053545f5374616e6461726454797065730000245f5def2900ec1bca3d67739839d5957000000001000000" +
        "0000000000000000080000000000000041000000810080001d0010000000000000005245464552454e434520544f2053" +
        "545f5374616e6461726454797065730053545f5374616e6461726454797065730000fcc3c0996b0a1734f7482cbaf17a" +
        "9fcb00000000000048000000010000000000000000000000080000000000000041000000810000000500050000000000" +
        "000050564f4944005558494e5400009519071800000000000000000000001800b8000000010000000000000000000000" +
        "08000000000000004100000081100000050000000000000000005558494e540000009519071800000000000000000000" +
        "007104000f01446973706c61794d696e56616c75650030000f0a446973706c61794d617856616c756500237866666666" +
        "66666666001201446973706c61794d696e56616c75655836340030001212446973706c61794d617856616c7565583634" +
        "002378666666666666666666666666666666660000000000b00100000100000000000000000000005400000000000000" +
        "410000008100000007000000000000000500555f556e696f6e0000004600000001000000000000000000000001000000" +
        "00000000210000008200000005000400000000000000424f4f4c5f00424f4f4c00009519071800000000000000000000" +
        "0030440000000100000001000000000000000200000000000000020000008200000004000300000000000000494e545f" +
        "00494e540000951907180000000000000000000000064800000001000000020000000000000004000000000000001300" +
        "000082000000060005000000000000005544494e545f005544494e540000951907180000000000000000000000084600" +
        "000001000000030000000000000004000000000000000400000082000000050004000000000000005245414c5f005245" +
        "414c00009519071800000000000000000000000d4e00000001000000040000000000000051000000000000001e000000" +
        "8200000007000a00000000000000535452494e475f00535452494e472838302900009519071800000000000000010000" +
        "00508e6d232d24f864bdf8e35e50ed83717000000000000068000000010000000000000000000000fc00000000000000" +
        "4100000081000000170007000000010000004152524159205b302e2e325d204f4620555f556e696f6e00555f556e696f" +
        "6e000000000000030000001ec1cb36f2baa5eb450b267176a9fab3000000000070000000010000000000000000000000" +
        "010000000000000021000000a11000000300000000000000000042495400000095190718000000000000000000000010" +
        "02000f01446973706c61794d696e56616c75650030000f01446973706c61794d617856616c7565003100000000000000" +
        "880900000100000000000000000000000c0000000000000041000000810000000700000000000000220053545f426974" +
        "7300000045000000010000000000000000000000010000000000000021000000a2000000050003000000000000004269" +
        "745f30004249540000951907180000000000000000000000104500000001000000010000000000000001000000010000" +
        "0021000000a2000000050003000000000000004269745f31004249540000951907180000000000000000000000104500" +
        "0000010000000200000000000000010000000200000021000000a2000000050003000000000000004269745f32004249" +
        "5400009519071800000000000000000000001045000000010000000300000000000000010000000300000021000000a2" +
        "000000050003000000000000004269745f33004249540000951907180000000000000000000000104500000001000000" +
        "0400000000000000010000000400000021000000a2000000050003000000000000004269745f34004249540000951907" +
        "1800000000000000000000001045000000010000000500000000000000010000000500000021000000a2000000050003" +
        "000000000000004269745f35004249540000951907180000000000000000000000104500000001000000060000000000" +
        "0000010000000600000021000000a2000000050003000000000000004269745f36004249540000951907180000000000" +
        "0000000000001045000000010000000700000000000000010000000700000021000000a2000000050003000000000000" +
        "004269745f37004249540000951907180000000000000000000000104500000001000000080000000000000001000000" +
        "0800000021000000a2000000050003000000000000004269745f38004249540000951907180000000000000000000000" +
        "1045000000010000000900000000000000010000000900000021000000a2000000050003000000000000004269745f39" +
        "0042495400009519071800000000000000000000001046000000010000000a00000000000000010000000a0000002100" +
        "0000a2000000060003000000000000004269745f31300042495400009519071800000000000000000000001046000000" +
        "010000000b00000000000000010000000b00000021000000a2000000060003000000000000004269745f313100424954" +
        "00009519071800000000000000000000001046000000010000000c00000000000000010000000c00000021000000a200" +
        "0000060003000000000000004269745f3132004249540000951907180000000000000000000000104600000001000000" +
        "0d00000000000000010000000d00000021000000a2000000060003000000000000004269745f31330042495400009519" +
        "071800000000000000000000001046000000010000000e00000000000000010000000e00000021000000a20000000600" +
        "03000000000000004269745f31340042495400009519071800000000000000000000001046000000010000000f000000" +
        "00000000010000000f00000021000000a2000000060003000000000000004269745f3135004249540000951907180000" +
        "000000000000000000104600000001000000100000000000000004000000040000000400000082000000050004000000" +
        "000000005245414c5f005245414c00009519071800000000000000000000000d46000000010000001100000000000000" +
        "010000004000000021000000a2000000060003000000000000004269745f313600424954000095190718000000000000" +
        "00000000001046000000010000001200000000000000010000004100000021000000a200000006000300000000000000" +
        "4269745f3137004249540000951907180000000000000000000000104600000001000000130000000000000001000000" +
        "4200000021000000a2000000060003000000000000004269745f31380042495400009519071800000000000000000000" +
        "001046000000010000001400000000000000010000004300000021000000a2000000060003000000000000004269745f" +
        "313900424954000095190718000000000000000000000010460000000100000015000000000000000100000044000000" +
        "21000000a2000000060003000000000000004269745f3230004249540000951907180000000000000000000000104600" +
        "0000010000001600000000000000010000004500000021000000a2000000060003000000000000004269745f32310042" +
        "495400009519071800000000000000000000001046000000010000001700000000000000010000004600000021000000" +
        "a2000000060003000000000000004269745f323200424954000095190718000000000000000000000010460000000100" +
        "00001800000000000000010000004700000021000000a2000000060003000000000000004269745f3233004249540000" +
        "9519071800000000000000000000001046000000010000001900000000000000010000004800000021000000a2000000" +
        "060003000000000000004269745f32340042495400009519071800000000000000000000001046000000010000001a00" +
        "000000000000010000004900000021000000a2000000060003000000000000004269745f323500424954000095190718" +
        "00000000000000000000001046000000010000001b00000000000000010000004a00000021000000a200000006000300" +
        "0000000000004269745f32360042495400009519071800000000000000000000001046000000010000001c0000000000" +
        "0000010000004b00000021000000a2000000060003000000000000004269745f32370042495400009519071800000000" +
        "000000000000001046000000010000001d00000000000000010000004c00000021000000a20000000600030000000000" +
        "00004269745f32380042495400009519071800000000000000000000001046000000010000001e000000000000000100" +
        "00004d00000021000000a2000000060003000000000000004269745f3239004249540000951907180000000000000000" +
        "0000001046000000010000001f00000000000000010000004e00000021000000a2000000060003000000000000004269" +
        "745f33300042495400009519071800000000000000000000001046000000010000002000000000000000010000004f00" +
        "000021000000a2000000060003000000000000004269745f333100424954000095190718000000000000000000000010" +
        "46000000010000002100000000000000010000005000000021000000a2000000060003000000000000004269745f3332" +
        "00424954000095190718000000000000000000000010bd9c692c0184537f7811f9dd1cd6f56d00005000000001000000" +
        "0000000000000000000000000000000041000000810000000e00000000000000000053545f456d707479537472756374" +
        "000000c0e7b8d4d88f1d065246d6bb59a0ef810000000000680000000100000000000000000000000800000000000000" +
        "41000000811000000d00000000000000000046425f456d707479426c6f636b000000caa000401d75f25d80b3596fe57d" +
        "e4eb0100070d506f75547970650046756e6374696f6e426c6f636b000000000060000000010000000000000000000000" +
        "080000000000000041000000811000000b000000000000000000495f496e74657266616365000000e8ccdd58d3b3f7eb" +
        "ec187cbec55091fd010012005463506c63496e7465726661636554797065000070010000010000000000000000000000" +
        "100000000000000041000000810000000400000000000000040047554944000000470000000100000000000000000000" +
        "00040000000000000013000000820000000500050000000000000044617461310044574f524400009519071800000000" +
        "000000000000000746000000010000000100000000000000020000000400000012000000820000000500040000000000" +
        "0000446174613200574f5244000095190718000000000000000000000004460000000100000002000000000000000200" +
        "000006000000120000008200000005000400000000000000446174613300574f52440000951907180000000000000000" +
        "000000045600000001000000030000000000000008000000080000001100000082000000050014000000000000004461" +
        "746134004152524159205b302e2e375d204f4620425954450000855d56fe7b92082d1043124f5f921e35951907180000" +
        "000000000000000000210000000000004800000001000000000000000000000010000000000000004100000081000000" +
        "05000400000000000000434c534944004755494400009519071800000000000000000000002400006000000001000000" +
        "000000000000000008000000000000001100000081000000140004000000010000004152524159205b302e2e375d204f" +
        "462042595445004259544500000000000008000000855d56fe7b92082d1043124f5f921e35000000";

    private final Map<String, AdsDataTypeTableEntry> types = new HashMap<>();

    private TwinCat3TypesTest() throws Exception {
        byte[] table = HexFormat.of().parseHex(TWINCAT3_DATA_TYPES);
        ReadBufferByteBased rb = buffer(table);
        for (int i = 0; i < 33; i++) {
            AdsDataTypeTableEntry entry = AdsDataTypeTableEntry.staticParse(rb, 255);
            types.put(entry.getMainName(), entry);
        }
        assertEquals(33, types.size());
        assertEquals(table.length * 8, rb.getPositionInBits(), "the table should be read to its end");
    }

    private static ReadBufferByteBased buffer(byte[] data) {
        return new ReadBufferByteBased(data,
            WithOption.WithUnsignedIntegerEncoding("unsigned-binary"),
            WithOption.WithSignedIntegerEncoding("twos-complement"),
            WithByteBasedOption.WithByteOrder("LITTLE_ENDIAN"));
    }

    private AdsDataTypeTableEntry type(String name) {
        AdsDataTypeTableEntry entry = types.get(name);
        assertNotNull(entry, name);
        return entry;
    }

    /** Where the buffer stood after the last {@link #read}. */
    private int end;

    private PlcValue read(String typeName, byte[] data) throws Exception {
        ReadBufferByteBased rb = buffer(data);
        PlcValue value = new ValueDecoder(types).decodeValueOf(rb, type(typeName));
        end = rb.getPositionInBits() / 8;
        return value;
    }

    /**
     * Each kind of type resolves to the type that is stored. Before, everything whose main name
     * was not a primitive resolved to a struct, and reading it failed.
     */
    @ParameterizedTest
    @CsvSource(delimiter = '|', value = {
        // Primitives keep their meaning: TIME-like types are not their encoding.
        "BOOL|BOOL|0", // its secondary name is BYTE
        "DT|DATE_AND_TIME|0",
        "LTIME|LTIME|0",
        "STRING(80)|STRING|80",
        // Enums, subranges and aliases are the type they name.
        "E_Enum|INT|0",
        "E_LintEnum|LINT|0",
        "INT (-4095..4095)|INT|0",
        "HRESULT|DINT|0",
        "OTCID|UDINT|0",
        "Tc2_System.T_MaxString|STRING|255",
        // What a pointer, a reference or an interface stores is an address, here of 64 bits.
        "POINTER TO ST_StandardTypes|ULINT|0",
        "REFERENCE TO ST_StandardTypes|ULINT|0",
        "PVOID|ULINT|0",
        "I_Interface|ULINT|0",
        "FB_EmptyBlock|ULINT|0",
    })
    void valueTypes(String typeName, PlcValueType valueType, int stringLength) {
        AdsTypeResolution.Leaf leaf = AdsTypeResolution.leafType(types, type(typeName));
        assertNotNull(leaf, typeName);
        assertEquals(valueType, leaf.plcValueType(), typeName);
        assertEquals(stringLength, leaf.stringLength(), typeName);
    }

    /** A symbol of each kind resolves to a tag that reads the type that is stored. */
    @ParameterizedTest
    @CsvSource(delimiter = '|', value = {
        // An enum or alias reads as the type it names.
        "E_Enum|INT|INT",
        "Tc2_System.T_MaxString|STRING|STRING(255)",
        "POINTER TO ST_StandardTypes|ULINT|POINTER TO ST_StandardTypes",
        // A struct alias reads as the struct, so the decoder looks up the struct.
        "CLSID|Struct|GUID",
        "U_Union|Struct|U_Union",
        "ST_EmptyStruct|Struct|ST_EmptyStruct",
        "ARRAY [0..7] OF BYTE|List|ARRAY [0..7] OF BYTE",
    })
    void symbolsResolve(String typeName, PlcValueType valueType, String decodedAs) {
        Map<String, AdsSymbolTableEntry> symbols = Map.of(
            "MAIN.x", symbol("MAIN.x", typeName, 0x4040, 0x100, type(typeName).getSize()));
        ResolvedAdsTag tag = new TagResolver(symbols, types).resolve(new SymbolicAdsTag("MAIN.x", null, List.of()));
        assertEquals(valueType, tag.plcValueType(), typeName);
        assertEquals(decodedAs, tag.dataTypeName(), typeName);
        assertEquals(type(typeName).getSize(), tag.sizeInBytes(), typeName);
    }

    /** A member of a struct alias is found in the struct it names. */
    @Test
    void memberOfAStructAlias() {
        Map<String, AdsSymbolTableEntry> symbols = Map.of(
            "MAIN.id", symbol("MAIN.id", "CLSID", 0x4040, 0x100, 16));
        ResolvedAdsTag tag = new TagResolver(symbols, types).resolve(new SymbolicAdsTag("MAIN.id.Data2", null, List.of()));
        assertEquals(0x104, tag.indexOffset());
        assertEquals(2, tag.sizeInBytes());
        assertEquals(PlcValueType.WORD, tag.plcValueType());
    }

    /** A struct alias is read as the struct it names. */
    @Test
    void readStructAlias() throws Exception {
        byte[] data = {0x01, 0x02, 0x03, 0x04, 0x05, 0x06, 0x07, 0x08, 0x09, 0x0a, 0x0b, 0x0c, 0x0d, 0x0e, 0x0f, 0x10};
        PlcValue value = read("CLSID", data);
        assertTrue(value.isStruct());
        assertEquals(0x04030201L, value.getValue("Data1").getLong());
        assertEquals(0x0605, value.getValue("Data2").getInteger());
        assertEquals(0x0807, value.getValue("Data3").getInteger());
        assertEquals(8, value.getValue("Data4").getLength());
        assertEquals(16, end);
    }

    /**
     * The members of a UNION all start at offset 0, so each is read from there rather than after
     * the one before it.
     */
    @Test
    void readUnion() throws Exception {
        byte[] data = new byte[84];
        System.arraycopy("AB".getBytes(StandardCharsets.US_ASCII), 0, data, 0, 2);
        PlcValue value = read("U_Union", data);
        assertTrue(value.getValue("BOOL_").getBoolean());
        assertEquals((short) 0x4241, value.getValue("INT_").getShort());
        assertEquals(0x4241L, value.getValue("UDINT_").getLong());
        assertEquals("AB", value.getValue("STRING_").getString());
        assertEquals(84, end);
    }

    /**
     * An array of structs advances by the size of the struct, padding included, whatever its
     * members covered.
     */
    @Test
    void readArrayOfUnions() throws Exception {
        byte[] data = new byte[3 * 84];
        put(data, 0, "first");
        put(data, 84, "second");
        put(data, 168, "third");
        PlcValue value = read("ARRAY [0..2] OF U_Union", data);
        assertEquals(3, value.getLength());
        assertEquals("first", value.getIndex(0).getValue("STRING_").getString());
        assertEquals("second", value.getIndex(1).getValue("STRING_").getString());
        assertEquals("third", value.getIndex(2).getValue("STRING_").getString());
        assertEquals(3 * 84, end);
    }

    private static void put(byte[] data, int offset, String text) {
        byte[] bytes = text.getBytes(StandardCharsets.US_ASCII);
        System.arraycopy(bytes, 0, data, offset, bytes.length);
    }

    /**
     * The BIT members of ST_Bits have their offsets counted in bits; the REAL among them is at a
     * byte offset.
     */
    @Test
    void readBits() throws Exception {
        byte[] data = {
            0b0000_0101, (byte) 0b1000_0000, 0, 0, // Bit_0, Bit_2 and Bit_15
            0x00, 0x00, (byte) 0xc0, 0x3f, // REAL_ = 1.5
            0b0000_0001, 0, 0, 0, // Bit_16
        };
        PlcValue value = read("ST_Bits", data);
        Map<String, Boolean> expected = Map.of(
            "Bit_0", true, "Bit_1", false, "Bit_2", true, "Bit_14", false, "Bit_15", true,
            "Bit_16", true, "Bit_17", false, "Bit_32", false);
        expected.forEach((bit, set) -> assertEquals(set.booleanValue(), value.getValue(bit).getBoolean(), bit));
        assertEquals(1.5f, value.getValue("REAL_").getFloat());
        assertEquals(12, end);
    }

    /** A struct without members occupies nothing and reads as an empty struct. */
    @Test
    void readEmptyStruct() throws Exception {
        PlcValue value = read("ST_EmptyStruct", new byte[]{(byte) 0xff});
        assertTrue(value.isStruct());
        assertTrue(value.getStruct().isEmpty());
        assertEquals(0, end);
    }

    /**
     * A struct with an enum, a subrange and a pointer among its members is read whole. Before,
     * one member the driver could not type failed the whole struct. A member with no place in the
     * struct's memory, such as a property, is left out.
     */
    @Test
    void readStructWithNamedTypes() throws Exception {
        types.put("ST_NamedTypes", struct("ST_NamedTypes", 24, List.of(
            field("ENUM_", "E_Enum", 0, 2),
            field("SUBRANGE_", "INT (-4095..4095)", 2, 2),
            field("LINT_ENUM_", "E_LintEnum", 8, 8),
            field("POINTER_", "POINTER TO ST_StandardTypes", 16, 8),
            field("PROPERTY_", "HRESULT", 0xFFFFFFFFL, 4))));
        byte[] data = {
            0x02, 0x00, // ENUM_ = 2
            (byte) 0xfb, (byte) 0xff, // SUBRANGE_ = -5
            0, 0, 0, 0, // padding
            0x07, 0, 0, 0, 0, 0, 0, 0, // LINT_ENUM_ = 7
            (byte) 0x88, 0x77, 0x66, 0x55, 0x44, 0x33, 0x22, 0x11, // POINTER_
        };
        PlcValue value = read("ST_NamedTypes", data);
        assertEquals((short) 2, value.getValue("ENUM_").getShort());
        assertEquals((short) -5, value.getValue("SUBRANGE_").getShort());
        assertEquals(7L, value.getValue("LINT_ENUM_").getLong());
        assertEquals(new BigInteger("1122334455667788", 16), value.getValue("POINTER_").getBigInteger());
        assertFalse(value.getStruct().containsKey("PROPERTY_"));
        assertEquals(24, end);
    }

    /** An enum or alias is written as the type it names. */
    @Test
    void writeNamedTypes() throws Exception {
        assertArrayEquals(new byte[]{0x02, 0x00}, write("E_Enum", new PlcINT(2)));
        assertArrayEquals(new byte[]{0x07, 0, 0, 0, 0, 0, 0, 0}, write("E_LintEnum", new PlcLINT(7L)));
        byte[] string = write("Tc2_System.T_MaxString", new PlcSTRING("abc"));
        assertArrayEquals(new byte[]{'a', 'b', 'c', 0}, Arrays.copyOf(string, 4));
    }

    private byte[] write(String typeName, PlcValue value) throws Exception {
        Map<String, AdsSymbolTableEntry> symbols = Map.of(
            "MAIN.x", symbol("MAIN.x", typeName, 0x4040, 0x100, type(typeName).getSize()));
        ResolvedAdsTag tag = new TagResolver(symbols, types).resolve(new SymbolicAdsTag("MAIN.x", null, List.of()));
        WriteBufferByteBased wb = new WriteBufferByteBased(new byte[(int) tag.sizeInBytes()],
            WithOption.WithUnsignedIntegerEncoding("unsigned-binary"),
            WithOption.WithSignedIntegerEncoding("twos-complement"),
            WithByteBasedOption.WithByteOrder("LITTLE_ENDIAN"));
        new ValueEncoder(types).encode(wb, tag, value);
        return wb.getBytes();
    }

    /** Types that name each other in a circle end the walk instead of looping. */
    @Test
    void aliasCycleEnds() {
        Map<String, AdsDataTypeTableEntry> cycle = new HashMap<>();
        cycle.put("T_A", field("T_A", "T_B", 0, 2));
        cycle.put("T_B", field("T_B", "T_A", 0, 2));
        assertNull(AdsTypeResolution.leafType(cycle, cycle.get("T_A")));
    }
}

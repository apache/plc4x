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

[discriminatedType BACnetTagHeader
    [simple        uint 4   tagNumber                                                                                   ]
    [simple        TagClass tagClass                                                                                    ]
    [simple        uint 3   lengthValueType                                                                             ]
    [optional      uint 8   extTagNumber    'tagNumber == 15'                                                           ]
    [virtual       uint 8   actualTagNumber 'tagNumber < 15 || extTagNumber == null ? tagNumber : extTagNumber'         ]
    [virtual       bit      isBoolean       'tagNumber == 1 && tagClass == TagClass.APPLICATION_TAGS'                   ]
    [virtual       bit      isConstructed   'tagClass == TagClass.CONTEXT_SPECIFIC_TAGS && lengthValueType == 6'        ]
    [virtual       bit      isPrimitiveAndNotBoolean '!isConstructed && !isBoolean'                                     ]
    [optional      uint 8   extLength       'isPrimitiveAndNotBoolean && lengthValueType == 5'                          ]
    [optional      uint 16  extExtLength    'isPrimitiveAndNotBoolean && lengthValueType == 5 && extLength != null && extLength == 254'    ]
    [optional      uint 32  extExtExtLength 'isPrimitiveAndNotBoolean && lengthValueType == 5 && extLength != null && extLength == 255'    ]
    [virtual       uint 32  actualLength    'isPrimitiveAndNotBoolean && lengthValueType == 5 && extLength != null && extLength == 255 && extExtExtLength != null ? extExtExtLength : (isPrimitiveAndNotBoolean && lengthValueType == 5 && extLength != null && extLength == 254 && extExtLength != null ? extExtLength : (isPrimitiveAndNotBoolean && lengthValueType == 5 && extLength != null ? extLength : lengthValueType))']
]

[discriminatedType BACnetApplicationTag
    [simple        BACnetTagHeader
                            header
    ]
    [validation    'header.tagClass == TagClass.APPLICATION_TAGS'    "should be a application tag"                      ]
    [virtual       uint 8   actualTagNumber 'header.actualTagNumber'                                                    ]
    [virtual       uint 32  actualLength    'header.actualLength'                                                       ]
    [typeSwitch actualTagNumber
        ['0x0' *Null
        ]
        ['0x1' *Boolean(BACnetTagHeader header)
            [simple BACnetTagPayloadBoolean('header.actualLength')
                                payload                                                                                 ]
            [virtual    bit     actualValue 'payload.value'                                                             ]
        ]
        ['0x2' *UnsignedInteger(BACnetTagHeader header)
            [simple BACnetTagPayloadUnsignedInteger('header.actualLength')
                                payload                                                                                 ]
            [virtual    uint 64 actualValue   'payload.actualValue'                                                     ]
        ]
        ['0x3' *SignedInteger(BACnetTagHeader header)
            [simple BACnetTagPayloadSignedInteger('header.actualLength')
                                payload                                                                                 ]
            [virtual    int 64  actualValue   'payload.actualValue'                                                     ]
        ]
        ['0x4' *Real
            [simple BACnetTagPayloadReal
                                payload                                                                                 ]

            [virtual    float 32     actualValue 'payload.value'                                                        ]
        ]
        ['0x5' *Double
            [simple BACnetTagPayloadDouble
                                payload                                                                                 ]
            [virtual    float 64     actualValue 'payload.value'                                                        ]
        ]
        ['0x6' *OctetString(BACnetTagHeader header)
            [simple BACnetTagPayloadOctetString('header.actualLength')
                                payload                                                                                 ]
        ]
        ['0x7' *CharacterString(BACnetTagHeader header)
            [simple BACnetTagPayloadCharacterString('header.actualLength')
                                payload                                                                                 ]
            [virtual vstring     value             'payload.value'                                                      ]
        ]
        ['0x8' *BitString(BACnetTagHeader header)
            [simple BACnetTagPayloadBitString('header.actualLength')
                                payload                                                                                 ]
        ]
        ['0x9' *Enumerated(BACnetTagHeader header)
            [simple BACnetTagPayloadEnumerated('header.actualLength')
                                payload                                                                                 ]
            [virtual  uint 32   actualValue 'payload.actualValue'                                                       ]
        ]
        ['0xA' *Date
            [simple BACnetTagPayloadDate
                                payload                                                                                 ]
        ]
        ['0xB' *Time
            [simple BACnetTagPayloadTime
                                payload                                                                                 ]
        ]
        ['0xC' *ObjectIdentifier
            [simple BACnetTagPayloadObjectIdentifier
                                payload                                                                                 ]
            [virtual    BACnetObjectType
                                objectType
                                               'payload.objectType'                                                     ]
            [virtual  uint 22   instanceNumber
                                               'payload.instanceNumber'                                                 ]
        ]
    ]
]

[discriminatedType BACnetContextTag(uint 8 tagNumberArgument, BACnetDataType dataType)
    [simple        BACnetTagHeader
                            header                                                                                      ]
    [validation    'header.actualTagNumber == tagNumberArgument' "tagnumber doesn't match" shouldFail=false             ]
    [validation    'header.tagClass == TagClass.CONTEXT_SPECIFIC_TAGS' "should be a context tag"                        ]
    [virtual       uint 4   tagNumber     'header.tagNumber'                                                            ]
    [virtual       uint 32  actualLength  'header.actualLength'                                                         ]
    [validation    'header.lengthValueType != 6 && header.lengthValueType != 7'
                   "length 6 and 7 reserved for opening and closing tag" shouldFail=false                               ]
    [typeSwitch dataType
        ['NULL' *Null(BACnetTagHeader header)
            [validation 'header.actualLength == 0' "length field should be 0"                                           ]
        ]
        ['BOOLEAN' *Boolean(BACnetTagHeader header)
            [validation 'header.actualLength == 1' "length field should be 1"                                           ]
            [simple  uint 8 value                                                                                       ]
            [simple BACnetTagPayloadBoolean('value')
                            payload                                                                                     ]
            [virtual bit    actualValue 'payload.value'                                                                 ]
        ]
        ['UNSIGNED_INTEGER' *UnsignedInteger(BACnetTagHeader header)
            [simple BACnetTagPayloadUnsignedInteger('header.actualLength')
                                payload                                                                                 ]
            [virtual    uint 64 actualValue 'payload.actualValue'                                                       ]
        ]
        ['SIGNED_INTEGER' *SignedInteger(BACnetTagHeader header)
            [simple BACnetTagPayloadSignedInteger('header.actualLength')
                                payload                                                                                 ]
            [virtual    int 64  actualValue 'payload.actualValue'                                                       ]
        ]
        ['REAL' *Real
            [simple BACnetTagPayloadReal
                                    payload                                                                             ]
            [virtual    float 32     actualValue 'payload.value'                                                        ]
        ]
        ['DOUBLE' *Double
            [simple BACnetTagPayloadDouble
                                payload                                                                                 ]

            [virtual    float 64     actualValue 'payload.value'                                                        ]
        ]
        ['OCTET_STRING' *OctetString(BACnetTagHeader header)
            [simple BACnetTagPayloadOctetString('header.actualLength')
                                payload                                                                                 ]
        ]
        ['CHARACTER_STRING' *CharacterString(BACnetTagHeader header)
            [simple BACnetTagPayloadCharacterString('header.actualLength')
                                payload                                                                                 ]
            [virtual vstring     value             'payload.value'                                                      ]
        ]
        ['BIT_STRING' *BitString(BACnetTagHeader header)
            [simple BACnetTagPayloadBitString('header.actualLength')
                                payload                                                                                 ]
        ]
        ['ENUMERATED' *Enumerated(BACnetTagHeader header)
            [simple BACnetTagPayloadEnumerated('header.actualLength')
                                payload                                                                                 ]
            [virtual  uint 32   actualValue 'payload.actualValue'                                                       ]
        ]
        ['DATE' *Date
            [simple BACnetTagPayloadDate
                                payload                                                                                 ]
        ]
        ['TIME' *Time
            [simple     BACnetTagPayloadTime
                                payload                                                                                 ]
        ]
        ['BACNET_OBJECT_IDENTIFIER' *ObjectIdentifier
            [simple  BACnetTagPayloadObjectIdentifier
                                payload                                                                                 ]
            [virtual BACnetObjectType
                                objectType 'payload.objectType'                                                         ]
            [virtual uint 22    instanceNumber
                                               'payload.instanceNumber'                                                 ]
        ]
        ['UNKNOWN' *Unknown(uint 32 actualLength)
            [array byte unknownData length 'actualLength'                                                               ]
        ]
    ]
]

[type BACnetOpeningTag(uint 8 tagNumberArgument)
    [simple        BACnetTagHeader header                                                                               ]
    [validation    'header.actualTagNumber == tagNumberArgument' "tagnumber doesn't match" shouldFail=false             ]
    [validation    'header.tagClass == TagClass.CONTEXT_SPECIFIC_TAGS' "should be a context tag"                        ]
    [validation    'header.lengthValueType == 6' "opening tag should have a value of 6"                                 ]
]

[type BACnetClosingTag(uint 8 tagNumberArgument)
    [simple        BACnetTagHeader header                                                                               ]
    [validation    'header.actualTagNumber == tagNumberArgument' "tagnumber doesn't match" shouldFail=false             ]
    [validation    'header.tagClass == TagClass.CONTEXT_SPECIFIC_TAGS' "should be a context tag"                        ]
    [validation    'header.lengthValueType == 7' "closing tag should have a value of 7"                                 ]
]

[type BACnetTagPayloadBoolean(uint 32 actualLength)
    [state       actualLength                       ]
    [virtual bit value          'actualLength == 1' ]
    [virtual bit isTrue         'value'             ]
    [virtual bit isFalse        '!value'            ]
]

[type BACnetTagPayloadUnsignedInteger(uint 32 actualLength)
    [state                  actualLength                         ]
    [virtual    bit         isUint8         'actualLength == 1'  ]
    [optional   uint  8     valueUint8      'isUint8'            ]
    [virtual    bit         isUint16        'actualLength == 2'  ]
    [optional   uint 16     valueUint16     'isUint16'           ]
    [virtual    bit         isUint24        'actualLength == 3'  ]
    [optional   uint 24     valueUint24     'isUint24'           ]
    [virtual    bit         isUint32        'actualLength == 4'  ]
    [optional   uint 32     valueUint32     'isUint32'           ]
    [virtual    bit         isUint40        'actualLength == 5'  ]
    [optional   uint 40     valueUint40     'isUint40'           ]
    [virtual    bit         isUint48        'actualLength == 6'  ]
    [optional   uint 48     valueUint48     'isUint48'           ]
    [virtual    bit         isUint56        'actualLength == 7'  ]
    [optional   uint 56     valueUint56     'isUint56'           ]
    [virtual    bit         isUint64        'actualLength == 8'  ]
    [optional   uint 64     valueUint64     'isUint64'           ]
    [validation '(isUint8 && valueUint8 != null) || (isUint16 && valueUint16 != null) || (isUint24 && valueUint24 != null)
              || (isUint32 && valueUint32 != null) || (isUint40 && valueUint40 != null) || (isUint48 && valueUint48 != null)
              || (isUint56 && valueUint56 != null) || (isUint64 && valueUint64 != null)' "unmapped or truncated integer length"]
    [virtual    uint 64     actualValue     'isUint8?valueUint8:(isUint16?valueUint16:(isUint24?valueUint24:(isUint32?valueUint32:(isUint40?valueUint40:(isUint48?valueUint48:(isUint56?valueUint56:valueUint64))))))']
]

[type BACnetTagPayloadSignedInteger(uint 32 actualLength)
    [state                  actualLength                         ]
    [virtual    bit         isInt8          'actualLength == 1'  ]
    [optional   int 8       valueInt8       'isInt8'             ]
    [virtual    bit         isInt16         'actualLength == 2'  ]
    [optional   int 16      valueInt16      'isInt16'            ]
    [virtual    bit         isInt24         'actualLength == 3'  ]
    [optional   int 24      valueInt24      'isInt24'            ]
    [virtual    bit         isInt32         'actualLength == 4'  ]
    [optional   int 32      valueInt32      'isInt32'            ]
    [virtual    bit         isInt40         'actualLength == 5'  ]
    [optional   int 40      valueInt40      'isInt40'            ]
    [virtual    bit         isInt48         'actualLength == 6'  ]
    [optional   int 48      valueInt48      'isInt48'            ]
    [virtual    bit         isInt56         'actualLength == 7'  ]
    [optional   int 56      valueInt56      'isInt56'            ]
    [virtual    bit         isInt64         'actualLength == 8'  ]
    [optional   int 64      valueInt64      'isInt64'            ]
    [validation '(isInt8 && valueInt8 != null) || (isInt16 && valueInt16 != null) || (isInt24 && valueInt24 != null)
              || (isInt32 && valueInt32 != null) || (isInt40 && valueInt40 != null) || (isInt48 && valueInt48 != null)
              || (isInt56 && valueInt56 != null) || (isInt64 && valueInt64 != null)' "unmapped or truncated integer length"]
    [virtual    int 64      actualValue     'isInt8?valueInt8:(isInt16?valueInt16:(isInt24?valueInt24:(isInt32?valueInt32:(isInt40?valueInt40:(isInt48?valueInt48:(isInt56?valueInt56:valueInt64))))))']
]

[type BACnetTagPayloadReal
    [simple float 32 value]
]

[type BACnetTagPayloadDouble
    [simple float 64 value]
]

[type BACnetTagPayloadOctetString(uint 32 actualLength)
    [array   byte    octets  length 'actualLength'              ]
]

[type BACnetTagPayloadCharacterString(uint 32 actualLength)
    [state                                   actualLength                            ]
    // The first byte is the encoding; the characters take (actualLength - 1) * 8 bits, which must fit the
    // signed 32 bits the string readers take
    [validation 'actualLength > 0' "a character string carries at least its encoding byte"]
    [validation 'actualLength <= 268435456' "a character string longer than 268435455 characters can not be read"]
    [simple     BACnetCharacterEncoding      encoding                                ]
    [virtual    int      32                  actualLengthInBit '(actualLength - 1) * 8']
    // TODO: call to string on encoding or add type conversion so we can use the enum above
    [simple     vstring 'actualLengthInBit'  value                 stringEncoding='"UTF8"']
]

[type BACnetTagPayloadBitString(uint 32 actualLength)
    // The first byte is the number of unused bits; the bits take (actualLength - 1) * 8 bits, which must fit
    // the signed 32 bits the array count is computed in
    [validation 'actualLength > 0' "a bit string carries at least its unused bits byte"]
    [validation 'actualLength <= 268435456' "a bit string longer than 268435455 bytes can not be read"]
    [simple     uint 8      unusedBits                                           ]
    // The unused bits are those of the last byte (0 to 7), and without a byte of bits there are none
    [validation 'unusedBits <= 7' "a bit string has more than 7 unused bits"]
    [validation 'actualLength > 1 || unusedBits == 0' "a bit string has more unused bits than bits"]
    [array      bit         data count '((actualLength - 1) * 8) - unusedBits'   ]
    [array      bit         unused count 'unusedBits'                            ]
]

[type BACnetTagPayloadEnumerated(uint 32 actualLength)
    [array   byte       data length 'actualLength']
    [virtual uint 32    actualValue 'STATIC_CALL("parseVarUint", data)'  ]
]

[type BACnetTagPayloadDate
    [virtual uint  8 wildcard '0xFF'                                    ]
    [simple  uint  8 yearMinus1900                                      ]
    [virtual bit    yearIsWildcard 'yearMinus1900 == wildcard'          ]
    [virtual uint 16 year 'yearMinus1900 + 1900'                        ]
    [simple  uint  8 month                                              ]
    [virtual bit    monthIsWildcard 'month == wildcard'                 ]
    [virtual bit    oddMonthWildcard 'month == 13'                      ]
    [virtual bit    evenMonthWildcard 'month == 14'                     ]
    [simple  uint  8 dayOfMonth                                         ]
    [virtual bit    dayOfMonthIsWildcard 'dayOfMonth == wildcard'       ]
    [virtual bit    lastDayOfMonthWildcard 'dayOfMonth == 32'           ]
    [virtual bit    oddDayOfMonthWildcard 'dayOfMonth == 33'            ]
    [virtual bit    evenDayOfMonthWildcard 'dayOfMonth == 34'           ]
    [simple  uint  8 dayOfWeek                                          ]
    [virtual bit    dayOfWeekIsWildcard 'dayOfWeek == wildcard'         ]
]

[type BACnetTagPayloadTime
    [virtual uint  8 wildcard '0xFF'                                    ]
    [simple  uint  8 hour                                               ]
    [virtual bit    hourIsWildcard 'hour == wildcard'                   ]
    [simple  uint  8 minute                                             ]
    [virtual bit    minuteIsWildcard 'minute == wildcard'               ]
    [simple  uint  8 second                                             ]
    [virtual bit    secondIsWildcard 'second == wildcard'               ]
    [simple  uint  8 fractional                                         ]
    [virtual bit    fractionalIsWildcard 'fractional == wildcard'       ]
]

[type BACnetTagPayloadObjectIdentifier
    [manual     BACnetObjectType    objectType         'STATIC_CALL("readObjectType", readBuffer)' 'STATIC_CALL("writeObjectType", writeBuffer, objectType)' '10']
    [manual     uint 10             proprietaryValue   'STATIC_CALL("readProprietaryObjectType", readBuffer, objectType)' 'STATIC_CALL("writeProprietaryObjectType", writeBuffer, objectType, proprietaryValue)' '0']
    [virtual    bit                 isProprietary      'objectType == BACnetObjectType.VENDOR_PROPRIETARY_VALUE']
    [simple     uint 22             instanceNumber                      ]
]

// plc4x helper enum
[enum uint 1 TagClass
    ['0x0' APPLICATION_TAGS                     ]
    ['0x1' CONTEXT_SPECIFIC_TAGS                ]
]

// plc4x helper enum
[enum uint 8 BACnetDataType
    ['0' NULL                                   ]
    ['1' BOOLEAN                                ]
    ['2' UNSIGNED_INTEGER                       ]
    ['3' SIGNED_INTEGER                         ]
    ['4' REAL                                   ]
    ['5' DOUBLE                                 ]
    ['6' OCTET_STRING                           ]
    ['7' CHARACTER_STRING                       ]
    ['8' BIT_STRING                             ]
    ['9' ENUMERATED                             ]
    ['10' DATE                                  ]
    ['11' TIME                                  ]
    ['12' BACNET_OBJECT_IDENTIFIER              ]
    ['33' UNKNOWN                               ]
]

// plc4x helper enum
[enum byte BACnetCharacterEncoding
    ['0x0' ISO_10646                            ] // UTF-8
    ['0x1' IBM_Microsoft_DBCS                   ]
    ['0x2' JIS_X_0208                           ]
    ['0x3' ISO_10646_4                          ] // (UCS-4)
    ['0x4' ISO_10646_2                          ] // (UCS-2)
    ['0x5' ISO_8859_1                           ]
]

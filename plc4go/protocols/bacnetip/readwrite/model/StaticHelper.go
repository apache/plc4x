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

package model

import (
	"context"
	"fmt"
	"math"
	"math/big"

	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

// maxEnumeratedLength is the most bytes an enumerated value takes: its value is an unsigned 32 bit number.
const maxEnumeratedLength = 4

// enumeratedBitLength returns the bits of an enumerated value of actualLength bytes, or an error when the
// length from the tag header does not fit an unsigned 32 bit number.
func enumeratedBitLength(actualLength uint32) (uint8, error) {
	if actualLength > maxEnumeratedLength {
		return 0, errors.Errorf("enumerated value of %d bytes exceeds the maximum of %d bytes", actualLength, maxEnumeratedLength)
	}
	return uint8(actualLength * 8), nil
}

func ReadEnumGenericFailing(ctx context.Context, readBuffer utils.ReadBuffer, actualLength uint32, template any) (any, error) {
	bitsToRead, err := enumeratedBitLength(actualLength)
	if err != nil {
		return nil, err
	}
	rawValue, err := readBuffer.ReadUint32("value", bitsToRead)
	if err != nil {
		return nil, err
	}
	switch template.(type) {
	case BACnetConfirmedServiceRequestDeviceCommunicationControlEnableDisable:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetConfirmedServiceRequestDeviceCommunicationControlEnableDisableKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetConfirmedServiceRequestDeviceCommunicationControlEnableDisable(rawValue), nil
	case BACnetConfirmedServiceRequestReinitializeDeviceReinitializedStateOfDevice:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetConfirmedServiceRequestReinitializeDeviceReinitializedStateOfDeviceKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetConfirmedServiceRequestReinitializeDeviceReinitializedStateOfDevice(rawValue), nil
	case BACnetSegmentation:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetSegmentationKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetSegmentation(rawValue), nil
	case BACnetAction:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetActionKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetAction(rawValue), nil
	case BACnetNotifyType:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetNotifyTypeKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetNotifyType(rawValue), nil
	case BACnetBinaryPV:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetBinaryPVKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetBinaryPV(rawValue), nil
	case BACnetLockStatus:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetLockStatusKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetLockStatus(rawValue), nil
	case BACnetDoorSecuredStatus:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetDoorSecuredStatusKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetDoorSecuredStatus(rawValue), nil
	case BACnetNodeType:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetNodeTypeKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetNodeType(rawValue), nil
	case BACnetProgramState:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetProgramStateKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetProgramState(rawValue), nil
	case BACnetProgramRequest:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetProgramRequestKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetProgramRequest(rawValue), nil
	case BACnetFileAccessMethod:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetFileAccessMethodKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetFileAccessMethod(rawValue), nil
	case BACnetAccumulatorRecordAccumulatorStatus:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetAccumulatorRecordAccumulatorStatusKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetAccumulatorRecordAccumulatorStatus(rawValue), nil
	case BACnetPolarity:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetPolarityKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetPolarity(rawValue), nil
	case BACnetShedState:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetShedStateKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetShedState(rawValue), nil
	case BACnetDoorValue:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetDoorValueKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetDoorValue(rawValue), nil
	case BACnetAccessPassbackMode:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetAccessPassbackModeKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetAccessPassbackMode(rawValue), nil
	case BACnetAccessRuleLocationSpecifier:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetAccessRuleLocationSpecifierKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetAccessRuleLocationSpecifier(rawValue), nil
	case BACnetAccessRuleTimeRangeSpecifier:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetAccessRuleTimeRangeSpecifierKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetAccessRuleTimeRangeSpecifier(rawValue), nil
	case BACnetAuthenticationFactorType:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetAuthenticationFactorTypeKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetAuthenticationFactorType(rawValue), nil
	case BACnetAuthenticationStatus:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetAuthenticationStatusKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetAuthenticationStatus(rawValue), nil
	case BACnetBackupState:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetBackupStateKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetBackupState(rawValue), nil
	case BACnetConfirmedServiceRequestConfirmedTextMessageMessagePriority:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetConfirmedServiceRequestConfirmedTextMessageMessagePriorityKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetConfirmedServiceRequestConfirmedTextMessageMessagePriority(rawValue), nil
	case BACnetConfirmedServiceRequestGetEnrollmentSummaryAcknowledgementFilter:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetConfirmedServiceRequestGetEnrollmentSummaryAcknowledgementFilterKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetConfirmedServiceRequestGetEnrollmentSummaryAcknowledgementFilter(rawValue), nil
	case BACnetConfirmedServiceRequestGetEnrollmentSummaryEventStateFilter:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetConfirmedServiceRequestGetEnrollmentSummaryEventStateFilterKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetConfirmedServiceRequestGetEnrollmentSummaryEventStateFilter(rawValue), nil
	case BACnetFaultType:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetFaultTypeKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetFaultType(rawValue), nil
	case BACnetIPMode:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetIPModeKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetIPMode(rawValue), nil
	case BACnetLiftCarDoorCommand:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetLiftCarDoorCommandKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetLiftCarDoorCommand(rawValue), nil
	case BACnetLiftGroupMode:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetLiftGroupModeKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetLiftGroupMode(rawValue), nil
	case BACnetLightingInProgress:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetLightingInProgressKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetLightingInProgress(rawValue), nil
	case BACnetNetworkNumberQuality:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetNetworkNumberQualityKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetNetworkNumberQuality(rawValue), nil
	case BACnetProtocolLevel:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetProtocolLevelKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetProtocolLevel(rawValue), nil
	case BACnetRouterEntryStatus:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetRouterEntryStatusKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetRouterEntryStatus(rawValue), nil
	case BACnetSecurityLevel:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetSecurityLevelKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetSecurityLevel(rawValue), nil
	case BACnetSecurityPolicy:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetSecurityPolicyKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetSecurityPolicy(rawValue), nil
	case BACnetTimerState:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetTimerStateKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetTimerState(rawValue), nil
	case BACnetTimerTransition:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetTimerTransitionKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetTimerTransition(rawValue), nil
	case BACnetUnconfirmedServiceChoice:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetUnconfirmedServiceChoiceKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetUnconfirmedServiceChoice(rawValue), nil
	case BACnetWriteStatus:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !BACnetWriteStatusKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BACnetWriteStatus(rawValue), nil
	case NPDUNetworkPriority:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !NPDUNetworkPriorityKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return NPDUNetworkPriority(rawValue), nil
	case SecurityResponseCode:
		if value := uint8(rawValue); rawValue > math.MaxUint8 || !SecurityResponseCodeKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return SecurityResponseCode(rawValue), nil
	case BVLCResultCode:
		if value := uint16(rawValue); rawValue > math.MaxUint16 || !BVLCResultCodeKnows(value) {
			return 0, errors.Errorf("unmapped value %d", rawValue)
		}
		return BVLCResultCode(rawValue), nil
	default:
		// Device data reaches this parser, so an unsupported template must fail the parse, not panic.
		return nil, errors.Errorf("support for %T not yet implemented", template)
	}
}

func ReadEnumGeneric(ctx context.Context, readBuffer utils.ReadBuffer, actualLength uint32, template any) (any, error) {
	bitsToRead, err := enumeratedBitLength(actualLength)
	if err != nil {
		return nil, err
	}
	rawValue, err := readBuffer.ReadUint32("value", bitsToRead)
	if err != nil {
		return nil, err
	}

	switch template.(type) {
	case ErrorClass:
		return ErrorClass(rawValue), nil
	case ErrorCode:
		return ErrorCode(rawValue), nil
	case BACnetAbortReason:
		return BACnetAbortReason(rawValue), nil
	case BACnetAccessAuthenticationFactorDisable:
		return BACnetAccessAuthenticationFactorDisable(rawValue), nil
	case BACnetAccessCredentialDisable:
		return BACnetAccessCredentialDisable(rawValue), nil
	case BACnetAccessCredentialDisableReason:
		return BACnetAccessCredentialDisableReason(rawValue), nil
	case BACnetAccessEvent:
		return BACnetAccessEvent(rawValue), nil
	case BACnetAccessUserType:
		return BACnetAccessUserType(rawValue), nil
	case BACnetAccessZoneOccupancyState:
		return BACnetAccessZoneOccupancyState(rawValue), nil
	case BACnetAuthorizationExemption:
		return BACnetAuthorizationExemption(rawValue), nil
	case BACnetAuthorizationMode:
		return BACnetAuthorizationMode(rawValue), nil
	case BACnetBinaryLightingPV:
		return BACnetBinaryLightingPV(rawValue), nil
	case BACnetDeviceStatus:
		return BACnetDeviceStatus(rawValue), nil
	case BACnetDoorAlarmState:
		return BACnetDoorAlarmState(rawValue), nil
	case BACnetDoorStatus:
		return BACnetDoorStatus(rawValue), nil
	case BACnetEngineeringUnits:
		return BACnetEngineeringUnits(rawValue), nil
	case BACnetEscalatorFault:
		return BACnetEscalatorFault(rawValue), nil
	case BACnetEscalatorMode:
		return BACnetEscalatorMode(rawValue), nil
	case BACnetEscalatorOperationDirection:
		return BACnetEscalatorOperationDirection(rawValue), nil
	case BACnetEventState:
		return BACnetEventState(rawValue), nil
	case BACnetEventType:
		return BACnetEventType(rawValue), nil
	case BACnetLifeSafetyMode:
		return BACnetLifeSafetyMode(rawValue), nil
	case BACnetLifeSafetyOperation:
		return BACnetLifeSafetyOperation(rawValue), nil
	case BACnetLifeSafetyState:
		return BACnetLifeSafetyState(rawValue), nil
	case BACnetLiftCarDirection:
		return BACnetLiftCarDirection(rawValue), nil
	case BACnetLiftCarDriveStatus:
		return BACnetLiftCarDriveStatus(rawValue), nil
	case BACnetLiftCarMode:
		return BACnetLiftCarMode(rawValue), nil
	case BACnetLiftFault:
		return BACnetLiftFault(rawValue), nil
	case BACnetLightingOperation:
		return BACnetLightingOperation(rawValue), nil
	case BACnetLightingTransition:
		return BACnetLightingTransition(rawValue), nil
	case BACnetLoggingType:
		return BACnetLoggingType(rawValue), nil
	case BACnetMaintenance:
		return BACnetMaintenance(rawValue), nil
	case BACnetNetworkPortCommand:
		return BACnetNetworkPortCommand(rawValue), nil
	case BACnetNetworkType:
		return BACnetNetworkType(rawValue), nil
	case BACnetObjectType:
		return BACnetObjectType(rawValue), nil
	case BACnetProgramError:
		return BACnetProgramError(rawValue), nil
	case BACnetPropertyIdentifier:
		return BACnetPropertyIdentifier(rawValue), nil
	case BACnetRelationship:
		return BACnetRelationship(rawValue), nil
	case BACnetReliability:
		return BACnetReliability(rawValue), nil
	case BACnetRejectReason:
		return BACnetRejectReason(rawValue), nil
	case BACnetRestartReason:
		return BACnetRestartReason(rawValue), nil
	case BACnetSilencedState:
		return BACnetSilencedState(rawValue), nil
	case BACnetVendorId:
		return BACnetVendorId(rawValue), nil
	case BACnetVTClass:
		return BACnetVTClass(rawValue), nil
	case BACnetAccumulatorRecordAccumulatorStatus:
		return BACnetAccumulatorRecordAccumulatorStatus(rawValue), nil
	default:
		return nil, errors.Errorf("support for %T not yet implemented", template)
	}
}

func ReadProprietaryEnumGeneric(ctx context.Context, readBuffer utils.ReadBuffer, actualLength uint32, shouldRead bool) (any, error) {
	if !shouldRead {
		return uint32(0), nil
	}
	// The value field right before this one read the same actualLength bytes (ReadEnumGeneric): go
	// back to where that field started and read them again. A length that ReadEnumGeneric would not
	// have read in full, or that reaches before the start of the data, would move the position back
	// past that field.
	bitsToRead, err := enumeratedBitLength(actualLength)
	if err != nil {
		return nil, err
	}
	pos := readBuffer.GetPos()
	if actualLength > pos {
		return nil, errors.Errorf("enumerated value of %d bytes starts before the data", actualLength)
	}
	readBuffer.Reset(pos - actualLength)
	return readBuffer.ReadUint32("proprietaryValue", bitsToRead)
}

func WriteEnumGeneric(ctx context.Context, writeBuffer utils.WriteBuffer, value any) error {
	if value == nil {
		return nil
	}
	bitsToWrite := uint8(0)
	var valueValue uint32
	// TODO: same here... how to do that generic???
	//var valueValue = value.(uint32)
	switch v := value.(type) {
	case ErrorClass:
		valueValue = uint32(v)
	case ErrorCode:
		valueValue = uint32(v)
	case BACnetAccessAuthenticationFactorDisable:
		if v == BACnetAccessAuthenticationFactorDisable_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetAccessCredentialDisable:
		if v == BACnetAccessCredentialDisable_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetAccessCredentialDisableReason:
		if v == BACnetAccessCredentialDisableReason_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetAccessEvent:
		if v == BACnetAccessEvent_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetAccessUserType:
		if v == BACnetAccessUserType_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetAccessZoneOccupancyState:
		if v == BACnetAccessZoneOccupancyState_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetAuthorizationExemption:
		if v == BACnetAuthorizationExemption_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetAuthorizationMode:
		if v == BACnetAuthorizationMode_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetBinaryLightingPV:
		if v == BACnetBinaryLightingPV_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetDeviceStatus:
		if v == BACnetDeviceStatus_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetDoorAlarmState:
		if v == BACnetDoorAlarmState_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetDoorStatus:
		if v == BACnetDoorStatus_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetEngineeringUnits:
		if v == BACnetEngineeringUnits_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetEscalatorFault:
		if v == BACnetEscalatorFault_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetEscalatorMode:
		if v == BACnetEscalatorMode_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetEscalatorOperationDirection:
		if v == BACnetEscalatorOperationDirection_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetEventState:
		if v == BACnetEventState_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetEventType:
		if v == BACnetEventType_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetLifeSafetyMode:
		if v == BACnetLifeSafetyMode_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetLifeSafetyOperation:
		if v == BACnetLifeSafetyOperation_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetLifeSafetyState:
		if v == BACnetLifeSafetyState_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetLiftCarDirection:
		if v == BACnetLiftCarDirection_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetLiftCarDriveStatus:
		if v == BACnetLiftCarDriveStatus_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetLiftCarMode:
		if v == BACnetLiftCarMode_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetLiftFault:
		if v == BACnetLiftFault_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetLightingOperation:
		if v == BACnetLightingOperation_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetLightingTransition:
		if v == BACnetLightingTransition_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetLoggingType:
		if v == BACnetLoggingType_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetMaintenance:
		if v == BACnetMaintenance_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetNetworkPortCommand:
		if v == BACnetNetworkPortCommand_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetNetworkType:
		if v == BACnetNetworkType_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetObjectType:
		if v == BACnetObjectType_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetProgramError:
		if v == BACnetProgramError_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetPropertyIdentifier:
		if v == BACnetPropertyIdentifier_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetRelationship:
		if v == BACnetRelationship_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetReliability:
		if v == BACnetReliability_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetRestartReason:
		if v == BACnetRestartReason_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetSilencedState:
		if v == BACnetSilencedState_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetVendorId:
		if v == BACnetVendorId_UNKNOWN_VENDOR {
			return nil
		}
		valueValue = uint32(v)
	case BACnetVTClass:
		if v == BACnetVTClass_VENDOR_PROPRIETARY_VALUE {
			return nil
		}
		valueValue = uint32(v)
	case BACnetAbortReason: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetAction: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetAccessPassbackMode: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetAuthenticationFactorType: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetAuthenticationStatus: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetBackupState: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetBinaryPV: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetConfirmedServiceRequestDeviceCommunicationControlEnableDisable: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetConfirmedServiceRequestReinitializeDeviceReinitializedStateOfDevice: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetDoorSecuredStatus: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetDoorValue: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetFaultType: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetFileAccessMethod: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetIPMode: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetLiftCarDoorCommand: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetLiftGroupMode: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetLightingInProgress: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetLockStatus: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetNetworkNumberQuality: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetNodeType: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetNotifyType: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetPolarity: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetProgramRequest: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetProgramState: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetProtocolLevel: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetRejectReason: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetSecurityLevel: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetSecurityPolicy: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetSegmentation: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetShedState: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetTimerState: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetTimerTransition: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetUnconfirmedServiceChoice: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetWriteStatus: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BVLCResultCode: // <<-- private enum is always defined
		valueValue = uint32(v)
	case NPDUNetworkPriority: // <<-- private enum is always defined
		valueValue = uint32(v)
	case MaxSegmentsAccepted: // <<-- private enum is always defined
		valueValue = uint32(v)
	case MaxApduLengthAccepted: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetAccumulatorRecordAccumulatorStatus: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetAccessRuleLocationSpecifier: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetAccessRuleTimeRangeSpecifier: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetConfirmedServiceRequestConfirmedTextMessageMessagePriority: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetConfirmedServiceRequestGetEnrollmentSummaryAcknowledgementFilter: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetConfirmedServiceRequestGetEnrollmentSummaryEventStateFilter: // <<-- private enum is always defined
		valueValue = uint32(v)
	case BACnetRouterEntryStatus: // <<-- private enum is always defined
		valueValue = uint32(v)
	case SecurityResponseCode: // <<-- private enum is always defined
		valueValue = uint32(v)
	default:
		panic(fmt.Sprintf("doesn't work yet... implement manually support for %T", value))
	}

	// As many octets as the tag header's length says (requiredLength), 3 included.
	bitsToWrite = uint8(8 * requiredLength(uint(valueValue)))
	var withWriterArgs []utils.WithWriterArgs
	if stringer, ok := value.(fmt.Stringer); ok {
		withWriterArgs = append(withWriterArgs, utils.WithAdditionalStringRepresentation(stringer.String()))
	}
	return writeBuffer.WriteUint32("value", bitsToWrite, valueValue, withWriterArgs...)
}

func WriteProprietaryEnumGeneric(ctx context.Context, writeBuffer utils.WriteBuffer, value uint32, shouldWrite bool) error {
	if !shouldWrite {
		return nil
	}
	bitsToWrite := uint8(8 * requiredLength(uint(value)))
	return writeBuffer.WriteUint32("proprietaryValue", bitsToWrite, value, utils.WithAdditionalStringRepresentation("VENDOR_PROPRIETARY_VALUE"))
}

// Deprecated: use generic above
func ReadObjectType(ctx context.Context, readBuffer utils.ReadBuffer) (any, error) {
	readValue, err := readBuffer.ReadUint16("objectType", 10)
	if err != nil {
		return 0, err
	}
	return BACnetObjectType(readValue), nil
}

// Deprecated: use generic above
func ReadProprietaryObjectType(ctx context.Context, readBuffer utils.ReadBuffer, value BACnetObjectType) (any, error) {
	if value != BACnetObjectType_VENDOR_PROPRIETARY_VALUE {
		return uint16(0), nil
	}
	// We need to reset our reader to the position we read before
	// TODO: maybe we reset to much here because pos is byte based
	// we consume the leftover bits before we reset to avoid trouble // TODO: we really need bit precision on resetting
	_, err := readBuffer.ReadUint8("", 6)
	if err != nil {
		return nil, err
	}
	readBuffer.Reset(readBuffer.GetPos() - 2)
	return readBuffer.ReadUint16("proprietaryObjectType", 10)
}

// Deprecated: use generic above
func WriteObjectType(ctx context.Context, writeBuffer utils.WriteBuffer, value BACnetObjectType) error {
	if value == BACnetObjectType_VENDOR_PROPRIETARY_VALUE {
		return nil
	}
	return writeBuffer.WriteUint16("objectType", 10, uint16(value), utils.WithAdditionalStringRepresentation(value.PLC4XEnumName()))
}

// Deprecated: use generic above
func WriteProprietaryObjectType(ctx context.Context, writeBuffer utils.WriteBuffer, baCnetObjectType BACnetObjectType, value uint16) error {
	if baCnetObjectType != BACnetObjectType_VENDOR_PROPRIETARY_VALUE {
		return nil
	}
	return writeBuffer.WriteUint16("proprietaryObjectType", 10, value, utils.WithAdditionalStringRepresentation(BACnetObjectType_VENDOR_PROPRIETARY_VALUE.PLC4XEnumName()))
}

// Deprecated: use generic above
func MapBACnetObjectType(ctx context.Context, rawObjectType BACnetContextTagEnumerated) BACnetObjectType {
	if rawObjectType == nil {
		// The object specifier names the object by its identifier only (isObjectType is false): there is no
		// type to map, and the zero value stands for the absent enum as everywhere in the generated code.
		return 0
	}
	if baCnetObjectType, ok := BACnetObjectTypeByValue(uint16(rawObjectType.GetActualValue())); !ok {
		return BACnetObjectType_VENDOR_PROPRIETARY_VALUE
	} else {
		return baCnetObjectType
	}
}

func IsBACnetConstructedDataClosingTag(ctx context.Context, readBuffer utils.ReadBuffer, instantTerminate bool, expectedTagNumber byte) func() bool {
	return func() bool {
		if instantTerminate {
			return true
		}
		oldPos := readBuffer.GetPos()
		// TODO: add graceful exit if we know already that we are at the end (we might need to add available bytes to reader)
		tagNumber, err := readBuffer.ReadUint8("", 4)
		if err != nil {
			return true
		}
		isContextTag, err := readBuffer.ReadBit("")
		if err != nil {
			return true
		}
		tagValue, err := readBuffer.ReadUint8("", 3)
		if err != nil {
			return true
		}

		foundOurClosingTag := isContextTag && tagNumber == expectedTagNumber && tagValue == 0x7
		readBuffer.Reset(oldPos)
		return foundOurClosingTag
	}
}

func ParseVarUint(ctx context.Context, data []byte) uint32 {
	if len(data) == 0 {
		return 0
	}
	bigInt := big.NewInt(0)
	return uint32(bigInt.SetBytes(data).Uint64())
}

func WriteVarUint(value uint32) []byte {
	if value == 0 {
		// An Enumerated or Unsigned 0 still has one data octet; big.Int encodes 0 as no bytes.
		return []byte{0}
	}
	return big.NewInt(int64(value)).Bytes()
}

func CreateBACnetTagHeaderBalanced(isContext bool, id uint8, value uint32) BACnetTagHeader {
	tagClass := TagClass_APPLICATION_TAGS
	if isContext {
		tagClass = TagClass_CONTEXT_SPECIFIC_TAGS
	}

	var tagNumber uint8
	var extTagNumber *uint8
	if id <= 14 {
		tagNumber = id
	} else {
		tagNumber = 0xF
		extTagNumber = &id
	}

	var lengthValueType uint8
	var extLength *uint8
	var extExtLength *uint16
	var extExtExtLength *uint32
	if value <= 4 {
		lengthValueType = uint8(value)
	} else {
		lengthValueType = 5
		// Depending on the length, we will either write it as an 8 bit, 32 bit, or 64 bit integer
		if value <= 253 {
			_extLength := uint8(value)
			extLength = &_extLength
		} else if value <= 65535 {
			_extLength := uint8(254)
			extLength = &_extLength
			_extExtLength := uint16(value)
			extExtLength = &_extExtLength
		} else {
			_extLength := uint8(255)
			extLength = &_extLength
			extExtExtLength = &value
		}
	}

	return NewBACnetTagHeader(tagNumber, tagClass, lengthValueType, extTagNumber, extLength, extExtLength, extExtExtLength)
}

func CreateBACnetApplicationTagNull() BACnetApplicationTagNull {
	header := CreateBACnetTagHeaderBalanced(false, uint8(BACnetDataType_NULL), 0)
	return NewBACnetApplicationTagNull(header)
}

func CreateBACnetContextTagNull(tagNumber uint8) BACnetContextTagNull {
	header := CreateBACnetTagHeaderBalanced(true, tagNumber, 0)
	return NewBACnetContextTagNull(header)
}

func CreateBACnetOpeningTag(tagNum uint8) BACnetOpeningTag {
	var tagNumber uint8
	var extTagNumber *uint8
	if tagNum <= 14 {
		tagNumber = tagNum
	} else {
		tagNumber = 0xF
		extTagNumber = &tagNum
	}
	header := NewBACnetTagHeader(tagNumber, TagClass_CONTEXT_SPECIFIC_TAGS, 0x6, extTagNumber, nil, nil, nil)
	return NewBACnetOpeningTag(header)
}

func CreateBACnetClosingTag(tagNum uint8) BACnetClosingTag {
	var tagNumber uint8
	var extTagNumber *uint8
	if tagNum <= 14 {
		tagNumber = tagNum
	} else {
		tagNumber = 0xF
		extTagNumber = &tagNum
	}
	header := NewBACnetTagHeader(tagNumber, TagClass_CONTEXT_SPECIFIC_TAGS, 0x7, extTagNumber, nil, nil, nil)
	return NewBACnetClosingTag(header)
}

func CreateBACnetApplicationTagObjectIdentifier(objectType uint16, instance uint32) BACnetApplicationTagObjectIdentifier {
	header := NewBACnetTagHeader(uint8(BACnetDataType_BACNET_OBJECT_IDENTIFIER), TagClass_APPLICATION_TAGS, uint8(4), nil, nil, nil, nil)
	objectTypeEnum, _ := BACnetObjectTypeByValue(objectType)
	proprietaryValue := uint16(0)
	if objectType >= 128 || !BACnetObjectTypeKnows(objectType) {
		objectTypeEnum = BACnetObjectType_VENDOR_PROPRIETARY_VALUE
		proprietaryValue = objectType
	}
	payload := NewBACnetTagPayloadObjectIdentifier(objectTypeEnum, proprietaryValue, instance)
	return NewBACnetApplicationTagObjectIdentifier(header, payload)
}

func CreateBACnetContextTagObjectIdentifier(tagNum uint8, objectType uint16, instance uint32) BACnetContextTagObjectIdentifier {
	header := NewBACnetTagHeader(tagNum, TagClass_CONTEXT_SPECIFIC_TAGS, uint8(4), nil, nil, nil, nil)
	objectTypeEnum, _ := BACnetObjectTypeByValue(objectType)
	proprietaryValue := uint16(0)
	if objectType >= 128 {
		objectTypeEnum = BACnetObjectType_VENDOR_PROPRIETARY_VALUE
		proprietaryValue = objectType
	}
	payload := NewBACnetTagPayloadObjectIdentifier(objectTypeEnum, proprietaryValue, instance)
	return NewBACnetContextTagObjectIdentifier(header, payload)
}

func CreateBACnetPropertyIdentifierTagged(tagNum uint8, propertyType uint32) BACnetPropertyIdentifierTagged {
	header := NewBACnetTagHeader(tagNum, TagClass_CONTEXT_SPECIFIC_TAGS, uint8(requiredLength(uint(propertyType))), nil, nil, nil, nil)
	propertyTypeEnum, _ := BACnetPropertyIdentifierByValue(propertyType)
	proprietaryValue := uint32(0)
	if !BACnetPropertyIdentifierKnows(propertyType) {
		propertyTypeEnum = BACnetPropertyIdentifier_VENDOR_PROPRIETARY_VALUE
		proprietaryValue = propertyType
	}
	return NewBACnetPropertyIdentifierTagged(header, propertyTypeEnum, proprietaryValue)
}

func CreateBACnetVendorIdApplicationTagged(vendorId uint16) BACnetVendorIdTagged {
	header := NewBACnetTagHeader(0x2, TagClass_APPLICATION_TAGS, uint8(requiredLength(uint(vendorId))), nil, nil, nil, nil)
	baCnetVendorId, _ := BACnetVendorIdByValue(vendorId)
	unknownVendorId := uint32(0)
	if !BACnetVendorIdKnows(vendorId) {
		baCnetVendorId = BACnetVendorId_UNKNOWN_VENDOR
		unknownVendorId = uint32(vendorId)
	}
	return NewBACnetVendorIdTagged(header, baCnetVendorId, unknownVendorId)
}

func CreateBACnetVendorIdContextTagged(tagNum uint8, vendorId uint16) BACnetVendorIdTagged {
	header := NewBACnetTagHeader(tagNum, TagClass_CONTEXT_SPECIFIC_TAGS, uint8(requiredLength(uint(vendorId))), nil, nil, nil, nil)
	baCnetVendorId, _ := BACnetVendorIdByValue(vendorId)
	unknownVendorId := uint32(0)
	if !BACnetVendorIdKnows(vendorId) {
		baCnetVendorId = BACnetVendorId_UNKNOWN_VENDOR
		unknownVendorId = uint32(vendorId)
	}
	return NewBACnetVendorIdTagged(header, baCnetVendorId, unknownVendorId)
}

func CreateBACnetApplicationTagUnsignedInteger(value uint) BACnetApplicationTagUnsignedInteger {
	length, payload := CreateUnsignedPayload(value)
	header := CreateBACnetTagHeaderBalanced(false, uint8(BACnetDataType_UNSIGNED_INTEGER), length)
	return NewBACnetApplicationTagUnsignedInteger(header, payload)
}

func CreateBACnetContextTagUnsignedInteger(tagNumber uint8, value uint) BACnetContextTagUnsignedInteger {
	length, payload := CreateUnsignedPayload(value)
	header := CreateBACnetTagHeaderBalanced(true, tagNumber, length)
	return NewBACnetContextTagUnsignedInteger(header, payload)
}

func CreateUnsignedPayload(value uint) (length uint32, payload BACnetTagPayloadUnsignedInteger) {
	var valueUint8 *uint8
	var valueUint16 *uint16
	var valueUint24 *uint32
	var valueUint32 *uint32
	var valueUint40 *uint64
	var valueUint48 *uint64
	var valueUint56 *uint64
	var valueUint64 *uint64
	v := uint64(value)
	length = requiredLength(value)
	switch length {
	case 1:
		_valueUint8 := uint8(v)
		valueUint8 = &_valueUint8
	case 2:
		_valueUint16 := uint16(v)
		valueUint16 = &_valueUint16
	case 3:
		_valueUint24 := uint32(v)
		valueUint24 = &_valueUint24
	case 4:
		_valueUint32 := uint32(v)
		valueUint32 = &_valueUint32
	case 5:
		valueUint40 = &v
	case 6:
		valueUint48 = &v
	case 7:
		valueUint56 = &v
	default:
		valueUint64 = &v
	}
	payload = NewBACnetTagPayloadUnsignedInteger(length, valueUint8, valueUint16, valueUint24, valueUint32, valueUint40, valueUint48, valueUint56, valueUint64)
	return
}

func CreateBACnetApplicationTagSignedInteger(value int) BACnetApplicationTagSignedInteger {
	length, payload := CreateSignedPayload(value)
	header := CreateBACnetTagHeaderBalanced(false, uint8(BACnetDataType_SIGNED_INTEGER), length)
	return NewBACnetApplicationTagSignedInteger(header, payload)
}

func CreateBACnetContextTagSignedInteger(tagNumber uint8, value int) BACnetContextTagSignedInteger {
	length, payload := CreateSignedPayload(value)
	header := CreateBACnetTagHeaderBalanced(true, tagNumber, length)
	return NewBACnetContextTagSignedInteger(header, payload)
}

// CreateSignedPayload encodes value in the fewest octets that hold it in two's complement (BACnet clause 20.2.5).
func CreateSignedPayload(value int) (uint32, BACnetTagPayloadSignedInteger) {
	var valueInt8 *int8
	var valueInt16 *int16
	var valueInt24 *int32
	var valueInt32 *int32
	var valueInt40 *int64
	var valueInt48 *int64
	var valueInt56 *int64
	var valueInt64 *int64
	v := int64(value)
	length := uint32(8)
	for octets := uint32(1); octets < 8; octets++ {
		limit := int64(1) << (8*octets - 1)
		if v >= -limit && v < limit {
			length = octets
			break
		}
	}
	switch length {
	case 1:
		_valueInt8 := int8(v)
		valueInt8 = &_valueInt8
	case 2:
		_valueInt16 := int16(v)
		valueInt16 = &_valueInt16
	case 3:
		_valueInt24 := int32(v)
		valueInt24 = &_valueInt24
	case 4:
		_valueInt32 := int32(v)
		valueInt32 = &_valueInt32
	case 5:
		valueInt40 = &v
	case 6:
		valueInt48 = &v
	case 7:
		valueInt56 = &v
	default:
		valueInt64 = &v
	}
	payload := NewBACnetTagPayloadSignedInteger(length, valueInt8, valueInt16, valueInt24, valueInt32, valueInt40, valueInt48, valueInt56, valueInt64)
	return length, payload
}

func CreatBACnetSegmentationTagged(value BACnetSegmentation) BACnetSegmentationTagged {
	header := CreateBACnetTagHeaderBalanced(false, 9, 1)
	return NewBACnetSegmentationTagged(header, value)
}

func CreateBACnetApplicationTagBoolean(value bool) BACnetApplicationTagBoolean {
	_value := uint32(0)
	if value {
		_value = 1
	}
	header := CreateBACnetTagHeaderBalanced(false, uint8(BACnetDataType_BOOLEAN), _value)
	return NewBACnetApplicationTagBoolean(header, NewBACnetTagPayloadBoolean(_value))
}

func CreateBACnetContextTagBoolean(tagNumber uint8, value bool) BACnetContextTagBoolean {
	header := CreateBACnetTagHeaderBalanced(true, tagNumber, 1)
	_value := uint8(0)
	if value {
		_value = 1
	}
	return NewBACnetContextTagBoolean(header, _value, NewBACnetTagPayloadBoolean(uint32(_value)))
}

func CreateBACnetApplicationTagReal(value float32) BACnetApplicationTagReal {
	header := CreateBACnetTagHeaderBalanced(false, uint8(BACnetDataType_REAL), 4)
	return NewBACnetApplicationTagReal(header, NewBACnetTagPayloadReal(value))
}

func CreateBACnetContextTagReal(tagNumber uint8, value float32) BACnetContextTagReal {
	header := CreateBACnetTagHeaderBalanced(true, tagNumber, 4)
	return NewBACnetContextTagReal(header, NewBACnetTagPayloadReal(value))
}

func CreateBACnetApplicationTagDouble(value float64) BACnetApplicationTagDouble {
	header := CreateBACnetTagHeaderBalanced(false, uint8(BACnetDataType_DOUBLE), 8)
	return NewBACnetApplicationTagDouble(header, NewBACnetTagPayloadDouble(value))
}

func CreateBACnetContextTagDouble(tagNumber uint8, value float64) BACnetContextTagDouble {
	header := CreateBACnetTagHeaderBalanced(true, tagNumber, 8)
	return NewBACnetContextTagDouble(header, NewBACnetTagPayloadDouble(value))
}

// CreateBACnetApplicationTagOctetString's header length is the number of octets: unlike a Character String or a
// Bit String, an Octet String has no leading octet before its content (ASHRAE 135 Clause 20.2.8).
func CreateBACnetApplicationTagOctetString(value []byte) BACnetApplicationTagOctetString {
	header := CreateBACnetTagHeaderBalanced(false, uint8(BACnetDataType_OCTET_STRING), uint32(len(value)))
	return NewBACnetApplicationTagOctetString(header, NewBACnetTagPayloadOctetString(value))
}

func CreateBACnetContextTagOctetString(tagNumber uint8, value []byte) BACnetContextTagOctetString {
	header := CreateBACnetTagHeaderBalanced(true, tagNumber, uint32(len(value)))
	return NewBACnetContextTagOctetString(header, NewBACnetTagPayloadOctetString(value))
}

func CreateBACnetApplicationTagCharacterString(baCnetCharacterEncoding BACnetCharacterEncoding, value string) BACnetApplicationTagCharacterString {
	header := CreateBACnetTagHeaderBalanced(false, uint8(BACnetDataType_CHARACTER_STRING), uint32(len(value)+1))
	return NewBACnetApplicationTagCharacterString(header, NewBACnetTagPayloadCharacterString(uint32(len(value)+1), baCnetCharacterEncoding, value))
}

func CreateBACnetContextTagCharacterString(tagNumber uint8, baCnetCharacterEncoding BACnetCharacterEncoding, value string) BACnetContextTagCharacterString {
	header := CreateBACnetTagHeaderBalanced(true, tagNumber, uint32(len(value)+1))
	return NewBACnetContextTagCharacterString(header, NewBACnetTagPayloadCharacterString(uint32(len(value)+1), baCnetCharacterEncoding, value))
}

func CreateBACnetApplicationTagBitString(value []bool) BACnetApplicationTagBitString {
	numberOfBytesNeeded := (len(value) + 7) / 8
	unusedBits := 8 - (len(value) % 8)
	if unusedBits == 8 {
		unusedBits = 0
	}
	header := CreateBACnetTagHeaderBalanced(false, uint8(BACnetDataType_BIT_STRING), uint32(numberOfBytesNeeded+1))
	return NewBACnetApplicationTagBitString(header, NewBACnetTagPayloadBitString(uint8(unusedBits), value, make([]bool, unusedBits)))
}

func CreateBACnetContextTagBitString(tagNumber uint8, value []bool) BACnetContextTagBitString {
	numberOfBytesNeeded := (len(value) + 7) / 8
	unusedBits := 8 - (len(value) % 8)
	if unusedBits == 8 {
		unusedBits = 0
	}
	header := CreateBACnetTagHeaderBalanced(true, tagNumber, uint32(numberOfBytesNeeded+1))
	return NewBACnetContextTagBitString(header, NewBACnetTagPayloadBitString(uint8(unusedBits), value, make([]bool, unusedBits)))
}

func CreateBACnetApplicationTagEnumerated(value uint32) BACnetApplicationTagEnumerated {
	length, payload := CreateEnumeratedPayload(value)
	header := CreateBACnetTagHeaderBalanced(false, uint8(BACnetDataType_ENUMERATED), length)
	return NewBACnetApplicationTagEnumerated(header, payload)
}

func CreateBACnetContextTagEnumerated(tagNumber uint8, value uint32) BACnetContextTagEnumerated {
	length, payload := CreateEnumeratedPayload(value)
	header := CreateBACnetTagHeaderBalanced(true, tagNumber, length)
	return NewBACnetContextTagEnumerated(header, payload)
}

func CreateEnumeratedPayload(value uint32) (uint32, BACnetTagPayloadEnumerated) {
	length := requiredLength(uint(value))
	data := WriteVarUint(value)
	payload := NewBACnetTagPayloadEnumerated(data)
	return length, payload
}

func CreateBACnetApplicationTagDate(year uint16, month, dayOfMonth, dayOfWeek uint8) BACnetApplicationTagDate {
	header := CreateBACnetTagHeaderBalanced(false, uint8(BACnetDataType_DATE), 4)
	yearMinus1900 := uint8(year - 1900)
	if year == 0xFF {
		yearMinus1900 = 0xFF
	}
	return NewBACnetApplicationTagDate(header, NewBACnetTagPayloadDate(yearMinus1900, month, dayOfMonth, dayOfWeek))
}

func CreateBACnetContextTagDate(tagNumber uint8, year uint16, month, dayOfMonth, dayOfWeek uint8) BACnetContextTagDate {
	header := CreateBACnetTagHeaderBalanced(true, tagNumber, 4)
	yearMinus1900 := uint8(year - 1900)
	if year == 0xFF {
		yearMinus1900 = 0xFF
	}
	return NewBACnetContextTagDate(header, NewBACnetTagPayloadDate(yearMinus1900, month, dayOfMonth, dayOfWeek))
}

func CreateBACnetApplicationTagTime(hour, minute, second, fractional uint8) BACnetApplicationTagTime {
	header := CreateBACnetTagHeaderBalanced(false, uint8(BACnetDataType_TIME), 4)
	return NewBACnetApplicationTagTime(header, NewBACnetTagPayloadTime(hour, minute, second, fractional))
}

func CreateBACnetContextTagTime(tagNumber uint8, hour, minute, second, fractional uint8) BACnetContextTagTime {
	header := CreateBACnetTagHeaderBalanced(true, tagNumber, 4)
	return NewBACnetContextTagTime(header, NewBACnetTagPayloadTime(hour, minute, second, fractional))
}

// requiredLength returns the fewest octets (1 to 8) that hold value unsigned.
func requiredLength(value uint) uint32 {
	length := uint32(1)
	for v := uint64(value) >> 8; v != 0; v >>= 8 {
		length++
	}
	return length
}

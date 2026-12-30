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

package bacnetip

import (
	"context"

	"github.com/apache/plc4x/plc4go/protocols/bacnetip/readwrite/model"
	"github.com/apache/plc4x/plc4go/spi/utils"
)

// DriverContext carries the resolved Configuration plus values derived from it
// (enum mappings, lifecycle flags) into the Connection layer. It is passed by
// value because all fields are small.
//
//go:generate go tool plc4xGenerator -type=DriverContext
type DriverContext struct {
	configuration Configuration

	// maxApduLengthAccepted is the Configuration.MaxApduLengthAccepted byte count
	// translated to its BACnet enum value (declared in confirmed requests).
	// E.g. 1476 → MaxApduLengthAccepted_NUM_OCTETS_1476.
	maxApduLengthAccepted model.MaxApduLengthAccepted `stringer:"true"`

	// segmentation is Configuration.SegmentationSupported translated to its
	// BACnet enum. Defaults to SEGMENTED_BOTH for unknown strings. It decides
	// the segmented-response-accepted bit of confirmed requests.
	segmentation model.BACnetSegmentation `stringer:"true"`

	// maxSegmentsAccepted is Configuration.MaxSegmentsAccepted translated to its
	// BACnet enum value (e.g. 16 → NUM_SEGMENTS_16).
	maxSegmentsAccepted model.MaxSegmentsAccepted `stringer:"true"`

	// peerMaxApduBytes is Configuration.PeerMaxApduLengthAccepted: the target
	// device's APDU ceiling in octets. 0 = unknown (requests are never segmented).
	peerMaxApduBytes uint16

	// peerAcceptsSegmentedRequests is derived from
	// Configuration.PeerSegmentationSupported: true when the peer declared it can
	// RECEIVE segmented requests ("segmented-both"/"segmented-receive").
	peerAcceptsSegmentedRequests bool

	awaitSetupComplete      bool
	awaitDisconnectComplete bool
}

func NewDriverContext(configuration Configuration) DriverContext {
	return DriverContext{
		configuration:                configuration,
		maxApduLengthAccepted:        bytesToMaxApduLength(configuration.MaxApduLengthAccepted),
		segmentation:                 stringToSegmentation(configuration.SegmentationSupported),
		maxSegmentsAccepted:          numToMaxSegments(configuration.MaxSegmentsAccepted),
		peerMaxApduBytes:             configuration.PeerMaxApduLengthAccepted,
		peerAcceptsSegmentedRequests: segmentationAcceptsSegmentedRequests(configuration.PeerSegmentationSupported),
		awaitSetupComplete:           true,
		awaitDisconnectComplete:      true,
	}
}

// acceptsSegmentedResponses is the segmented-response-accepted bit of this client's confirmed requests:
// set when segmentation-supported says it receives segments (segmented-both, segmented-receive).
func (d DriverContext) acceptsSegmentedResponses() bool {
	return d.segmentation == model.BACnetSegmentation_SEGMENTED_BOTH ||
		d.segmentation == model.BACnetSegmentation_SEGMENTED_RECEIVE
}

// withApduTimeout bounds the wait for the answer to a confirmed request that is not sent in segments by
// apdu-timeout-ms. A context without a deadline would leave the wait to the codec's receive timeout of a
// minute. A DriverContext built without a configuration (tests) has no APDU timeout and waits as the caller's
// context says.
func (d DriverContext) withApduTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if d.configuration.ApduTimeout <= 0 {
		return context.WithCancel(ctx)
	}
	return utils.WithNamedTimeout(ctx, "apdu-timeout-ms", d.configuration.ApduTimeout)
}

// segmentationAcceptsSegmentedRequests reports whether a peer declaring the
// given segmentation-supported string can receive segmented confirmed requests.
// Unlike stringToSegmentation (which defaults OUR capability to segmented-both
// for unknown strings), an unknown or empty PEER capability must conservatively
// mean "no".
func segmentationAcceptsSegmentedRequests(s string) bool {
	switch s {
	case "segmented-both", "segmented-receive":
		return true
	default:
		return false
	}
}

// bytesToMaxApduLength picks the largest BACnet APDU-length enum whose byte count
// fits within the user-specified ceiling. A user value below the minimum (50) is
// clamped to MINIMUM_MESSAGE_SIZE.
func bytesToMaxApduLength(bytes uint16) model.MaxApduLengthAccepted {
	switch {
	case bytes >= 1476:
		return model.MaxApduLengthAccepted_NUM_OCTETS_1476
	case bytes >= 1024:
		return model.MaxApduLengthAccepted_NUM_OCTETS_1024
	case bytes >= 480:
		return model.MaxApduLengthAccepted_NUM_OCTETS_480
	case bytes >= 206:
		return model.MaxApduLengthAccepted_NUM_OCTETS_206
	case bytes >= 128:
		return model.MaxApduLengthAccepted_NUM_OCTETS_128
	default:
		return model.MaxApduLengthAccepted_MINIMUM_MESSAGE_SIZE
	}
}

func stringToSegmentation(s string) model.BACnetSegmentation {
	switch s {
	case "segmented-transmit":
		return model.BACnetSegmentation_SEGMENTED_TRANSMIT
	case "segmented-receive":
		return model.BACnetSegmentation_SEGMENTED_RECEIVE
	case "no-segmentation":
		return model.BACnetSegmentation_NO_SEGMENTATION
	default:
		return model.BACnetSegmentation_SEGMENTED_BOTH
	}
}

// numToMaxSegments picks the smallest BACnet MaxSegmentsAccepted enum whose count
// is greater than or equal to n. 0 is treated as "unspecified".
func numToMaxSegments(n uint8) model.MaxSegmentsAccepted {
	switch {
	case n == 0:
		return model.MaxSegmentsAccepted_UNSPECIFIED
	case n <= 2:
		return model.MaxSegmentsAccepted_NUM_SEGMENTS_02
	case n <= 4:
		return model.MaxSegmentsAccepted_NUM_SEGMENTS_04
	case n <= 8:
		return model.MaxSegmentsAccepted_NUM_SEGMENTS_08
	case n <= 16:
		return model.MaxSegmentsAccepted_NUM_SEGMENTS_16
	case n <= 32:
		return model.MaxSegmentsAccepted_NUM_SEGMENTS_32
	case n <= 64:
		return model.MaxSegmentsAccepted_NUM_SEGMENTS_64
	default:
		return model.MaxSegmentsAccepted_MORE_THAN_64_SEGMENTS
	}
}

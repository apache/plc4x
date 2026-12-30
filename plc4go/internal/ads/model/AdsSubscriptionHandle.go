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
	"runtime/debug"
	"slices"
	"sync"
	"time"

	"github.com/rs/zerolog"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	apiValues "github.com/apache/plc4x/plc4go/pkg/api/values"
	"github.com/apache/plc4x/plc4go/spi"
	spiModel "github.com/apache/plc4x/plc4go/spi/model"
	"github.com/apache/plc4x/plc4go/spi/options"
)

//go:generate go tool plc4xGenerator -type=AdsSubscriptionHandle
type AdsSubscriptionHandle struct {
	// The embedded default handle makes the handle unsubscribable through
	// DefaultPlcUnsubscriptionRequest, which finds the subscriber through it.
	*spiModel.DefaultPlcSubscriptionHandle `ignore:"true"`

	subscriber     spi.PlcSubscriber
	tagName        string
	directTag      DirectPlcTag
	consumers      []apiModel.PlcSubscriptionEventConsumer
	consumersMutex sync.RWMutex `ignore:"true"`

	log      zerolog.Logger       `ignore:"true"`
	_options []options.WithOption // Used to pass them downstream
}

func NewAdsSubscriptionHandle(subscriber spi.PlcSubscriber, tagName string, directTag DirectPlcTag, _options ...options.WithOption) *AdsSubscriptionHandle {
	customLogger := options.ExtractCustomLoggerOrDefaultToGlobal(_options...)
	handle := &AdsSubscriptionHandle{
		subscriber: subscriber,
		tagName:    tagName,
		directTag:  directTag,
		consumers:  []apiModel.PlcSubscriptionEventConsumer{},
		log:        customLogger,
		_options:   _options,
	}
	handle.DefaultPlcSubscriptionHandle = spiModel.NewDefaultPlcSubscriptionHandleWithHandleToRegister(subscriber, handle)
	return handle
}

func (t *AdsSubscriptionHandle) Register(consumer apiModel.PlcSubscriptionEventConsumer) apiModel.PlcConsumerRegistration {
	t.consumersMutex.Lock()
	t.consumers = append(t.consumers, consumer)
	t.consumersMutex.Unlock()
	return spiModel.NewDefaultPlcConsumerRegistration(t.subscriber, consumer, t)
}

func (t *AdsSubscriptionHandle) GetNumConsumers() int {
	t.consumersMutex.RLock()
	defer t.consumersMutex.RUnlock()
	return len(t.consumers)
}

func (t *AdsSubscriptionHandle) GetDirectTag() DirectPlcTag {
	return t.directTag
}

func (t *AdsSubscriptionHandle) PublishPlcValue(value apiValues.PlcValue) {
	event := NewSubscriptionEvent(
		map[string]apiModel.PlcTag{t.tagName: t.directTag},
		map[string]apiModel.PlcSubscriptionType{t.tagName: apiModel.SubscriptionChangeOfState},
		map[string]time.Duration{t.tagName: time.Second},
		map[string]apiModel.PlcResponseCode{t.tagName: apiModel.PlcResponseCode_OK},
		map[string]apiValues.PlcValue{t.tagName: value},
		append(t._options, options.WithCustomLogger(t.log))...,
	)
	t.consumersMutex.RLock()
	consumers := slices.Clone(t.consumers)
	t.consumersMutex.RUnlock()
	for _, consumer := range consumers {
		t.invokeConsumer(consumer, &event)
	}
}

func (t *AdsSubscriptionHandle) invokeConsumer(consumer apiModel.PlcSubscriptionEventConsumer, event apiModel.PlcSubscriptionEvent) {
	defer func() {
		if err := recover(); err != nil {
			t.log.Error().
				Str("stack", string(debug.Stack())).
				Interface("err", err).
				Str("tagName", t.tagName).
				Msg("subscription consumer panic-ed")
		}
	}()
	consumer(event)
}

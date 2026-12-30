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
	"runtime/debug"
	"sync"
	"time"

	apiModel "github.com/apache/plc4x/plc4go/pkg/api/model"
	apiValues "github.com/apache/plc4x/plc4go/pkg/api/values"
	"github.com/apache/plc4x/plc4go/spi"
	"github.com/apache/plc4x/plc4go/spi/errors"
	"github.com/apache/plc4x/plc4go/spi/interceptors"
)

var _ apiModel.PlcWriteRequestBuilder = &DefaultPlcWriteRequestBuilder{}

//go:generate go tool plc4xGenerator -type=DefaultPlcWriteRequestBuilder
type DefaultPlcWriteRequestBuilder struct {
	writer                  spi.PlcWriter       `ignore:"true"`
	tagHandler              spi.PlcTagHandler   `ignore:"true"`
	valueHandler            spi.PlcValueHandler `ignore:"true"`
	tagNames                []string
	tagAddresses            map[string]string
	tags                    map[string]apiModel.PlcTag
	values                  map[string]any
	writeRequestInterceptor interceptors.WriteRequestInterceptor `ignore:"true"`
}

func NewDefaultPlcWriteRequestBuilder(tagHandler spi.PlcTagHandler, valueHandler spi.PlcValueHandler, writer spi.PlcWriter) apiModel.PlcWriteRequestBuilder {
	return &DefaultPlcWriteRequestBuilder{
		writer:       writer,
		tagHandler:   tagHandler,
		valueHandler: valueHandler,
		tagNames:     make([]string, 0),
		tagAddresses: map[string]string{},
		tags:         map[string]apiModel.PlcTag{},
		values:       map[string]any{},
	}
}

func NewDefaultPlcWriteRequestBuilderWithInterceptor(tagHandler spi.PlcTagHandler, valueHandler spi.PlcValueHandler, writer spi.PlcWriter, writeRequestInterceptor interceptors.WriteRequestInterceptor) apiModel.PlcWriteRequestBuilder {
	return &DefaultPlcWriteRequestBuilder{
		writer:                  writer,
		tagHandler:              tagHandler,
		valueHandler:            valueHandler,
		tagNames:                make([]string, 0),
		tagAddresses:            map[string]string{},
		tags:                    map[string]apiModel.PlcTag{},
		values:                  map[string]any{},
		writeRequestInterceptor: writeRequestInterceptor,
	}
}

func (m *DefaultPlcWriteRequestBuilder) GetWriter() spi.PlcWriter {
	return m.writer
}

func (m *DefaultPlcWriteRequestBuilder) GetWriteRequestInterceptor() interceptors.WriteRequestInterceptor {
	return m.writeRequestInterceptor
}

func (m *DefaultPlcWriteRequestBuilder) AddTagAddress(name string, tagAddress string, value any) apiModel.PlcWriteRequestBuilder {
	m.tagNames = append(m.tagNames, name)
	m.tagAddresses[name] = tagAddress
	m.values[name] = value
	return m
}

func (m *DefaultPlcWriteRequestBuilder) AddTag(name string, tag apiModel.PlcTag, value any) apiModel.PlcWriteRequestBuilder {
	m.tagNames = append(m.tagNames, name)
	m.tags[name] = tag
	m.values[name] = value
	return m
}

func (m *DefaultPlcWriteRequestBuilder) Build() (apiModel.PlcWriteRequest, error) {
	// Parse any unparsed tagAddresses
	for _, name := range m.tagNames {
		if tagAddress, ok := m.tagAddresses[name]; ok {
			tag, err := m.tagHandler.ParseTag(tagAddress)
			if err != nil {
				return nil, errors.Wrapf(err, "Error parsing tag query: %s", tagAddress)
			}
			m.tags[name] = tag
		}
	}
	// Reset the queries
	m.tagAddresses = map[string]string{}

	// Process the values for tags.
	plcValues := make(map[string]apiValues.PlcValue)
	for name, tag := range m.tags {
		value, err := m.valueHandler.NewPlcValue(tag, m.values[name])
		if err != nil {
			if tag == nil {
				return nil, errors.New("Error parsing value for nil tag")
			}
			return nil, errors.Wrapf(err, "Error parsing value of type: %s", tag.GetValueType())
		}
		plcValues[name] = value
	}
	return NewDefaultPlcWriteRequest(m.tags, m.tagNames, plcValues, m.writer, m.writeRequestInterceptor), nil
}

var _ apiModel.PlcWriteRequest = &DefaultPlcWriteRequest{}

//go:generate go tool plc4xGenerator -type=DefaultPlcWriteRequest
type DefaultPlcWriteRequest struct {
	*DefaultPlcTagRequest
	values                  map[string]apiValues.PlcValue
	writer                  spi.PlcWriter                        `ignore:"true"`
	writeRequestInterceptor interceptors.WriteRequestInterceptor `ignore:"true"`

	wg sync.WaitGroup // use to track spawned go routines
}

func NewDefaultPlcWriteRequest(tags map[string]apiModel.PlcTag, tagNames []string, values map[string]apiValues.PlcValue, writer spi.PlcWriter, writeRequestInterceptor interceptors.WriteRequestInterceptor) apiModel.PlcWriteRequest {
	return &DefaultPlcWriteRequest{DefaultPlcTagRequest: NewDefaultPlcTagRequest(tags, tagNames), values: values, writer: writer, writeRequestInterceptor: writeRequestInterceptor}
}

func (d *DefaultPlcWriteRequest) Execute(ctx context.Context) <-chan apiModel.PlcWriteRequestResult {
	if d.writeRequestInterceptor != nil {
		return d.ExecuteWithContextAndInterceptor(ctx)
	}

	return d.writer.Write(ctx, d)
}

func (d *DefaultPlcWriteRequest) ExecuteWithContextAndInterceptor(ctx context.Context) <-chan apiModel.PlcWriteRequestResult {
	// Split the requests up into multiple ones.
	writeRequests := d.writeRequestInterceptor.InterceptWriteRequest(ctx, d)
	if len(writeRequests) == 0 && ctx != nil && ctx.Err() != nil {
		resultChannel := make(chan apiModel.PlcWriteRequestResult, 1)
		resultChannel <- NewDefaultPlcWriteRequestResult(d, nil, ctx.Err())
		return resultChannel
	}
	// Shortcut for single-request-requests
	if len(writeRequests) == 1 {
		return d.writer.Write(ctx, writeRequests[0])
	}
	// Create a sub-result-channel slice
	var subResultChannels []<-chan apiModel.PlcWriteRequestResult

	// Iterate over all requests and add the result-channels to the list
	for _, subRequest := range writeRequests {
		subResultChannels = append(subResultChannels, d.writer.Write(ctx, subRequest))
		// TODO: Replace this with a real queueing of requests. Later on we need throttling. At the moment this avoids race condition as the read above writes to fast on the line which is a problem for the test
		time.Sleep(4 * time.Millisecond)
	}

	// Create a new result-channel, which completes as soon as all sub-result-channels have returned
	resultChannel := make(chan apiModel.PlcWriteRequestResult, 1)
	d.wg.Go(func() {
		defer func() {
			if err := recover(); err != nil {
				resultChannel <- NewDefaultPlcWriteRequestResult(d, nil, errors.Errorf("panic-ed %v. Stack: %s", err, debug.Stack()))
			}
		}()
		var subResults []apiModel.PlcWriteRequestResult
		// Iterate over all sub-results
		for _, subResultChannel := range subResultChannels {
			select {
			case <-ctx.Done():
				resultChannel <- &DefaultPlcWriteRequestResult{Request: d, Err: ctx.Err()}
				return
			case subResult := <-subResultChannel:
				subResults = append(subResults, subResult)
			}
		}
		// As soon as all are done, process the results
		result := d.writeRequestInterceptor.ProcessWriteResponses(ctx, d, subResults)
		// Return the final result
		resultChannel <- result
	})
	return resultChannel
}

func (d *DefaultPlcWriteRequest) GetWriter() spi.PlcWriter {
	return d.writer
}

func (d *DefaultPlcWriteRequest) GetWriteRequestInterceptor() interceptors.WriteRequestInterceptor {
	return d.writeRequestInterceptor
}

func (d *DefaultPlcWriteRequest) GetValue(name string) apiValues.PlcValue {
	// TODO: guard
	return d.values[name]
}

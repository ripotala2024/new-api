package main

import (
	"errors"
	"fmt"
	"testing"

	"github.com/aliyun/aliyun-oss-go-sdk/oss"
	"github.com/stretchr/testify/assert"
)

func TestClassifyOSSError(t *testing.T) {
	tests := []struct {
		name string
		in   error
		want error
	}{
		{
			name: "404 NoSuchKey 表示对象尚未创建",
			in:   oss.ServiceError{Code: "NoSuchKey", StatusCode: 404},
			want: errObjectAbsent,
		},
		{
			name: "409 PositionNotEqualToLength 表示追加位置过期",
			in:   oss.ServiceError{Code: "PositionNotEqualToLength", StatusCode: 409},
			want: errPositionMismatch,
		},
		{
			name: "nil 原样返回",
			in:   nil,
			want: nil,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := classifyOSSError(tc.in)
			if tc.want == nil {
				assert.NoError(t, got)
				return
			}
			assert.ErrorIs(t, got, tc.want)
		})
	}
}

func TestClassifyOSSError_UnrelatedErrorPassesThrough(t *testing.T) {
	original := fmt.Errorf("network unreachable")
	got := classifyOSSError(original)

	assert.ErrorIs(t, got, original)
	assert.False(t, errors.Is(got, errObjectAbsent))
	assert.False(t, errors.Is(got, errPositionMismatch))
}

// fakeObjectStore 在内存中模拟按位置追加的对象存储。
// appendErrs 允许按调用序注入错误，用于驱动重试路径。
type fakeObjectStore struct {
	objects    map[string][]byte
	appendErrs []error
	appendCall int
	sizeCalls  int
}

func newFakeObjectStore() *fakeObjectStore {
	return &fakeObjectStore{objects: make(map[string][]byte)}
}

func (f *fakeObjectStore) Size(key string) (int64, error) {
	f.sizeCalls++
	data, ok := f.objects[key]
	if !ok {
		return 0, errObjectAbsent
	}
	return int64(len(data)), nil
}

func (f *fakeObjectStore) Append(key string, data []byte, position int64) (int64, error) {
	call := f.appendCall
	f.appendCall++
	if call < len(f.appendErrs) && f.appendErrs[call] != nil {
		return 0, f.appendErrs[call]
	}

	existing := f.objects[key]
	if position != int64(len(existing)) {
		return 0, errPositionMismatch
	}
	f.objects[key] = append(existing, data...)
	return int64(len(f.objects[key])), nil
}

// 编译期确认 fake 与真实实现都满足接口。
var (
	_ traceObjectStore = (*fakeObjectStore)(nil)
	_ traceObjectStore = (*ossObjectStore)(nil)
)

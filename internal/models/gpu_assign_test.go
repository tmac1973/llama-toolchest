package models

import (
	"fmt"
	"testing"
)

func TestDeviceIndicesForConfig(t *testing.T) {
	cases := []struct {
		cfg  ModelConfig
		want []int
	}{
		{ModelConfig{GPUAssign: "all"}, nil},
		{ModelConfig{}, nil},
		{ModelConfig{GPUAssign: "2"}, []int{2}},
		{ModelConfig{GPUAssign: "0,2"}, []int{0, 2}},
		{ModelConfig{GPUAssign: "tensor:1,2"}, []int{1, 2}},
		{ModelConfig{GPUAssign: "tensor-3"}, nil},
		{ModelConfig{TensorSplit: "0,1,1"}, []int{1, 2}},
	}
	for _, tc := range cases {
		got := DeviceIndicesForConfig(&tc.cfg, 3)
		if fmt.Sprint(got) != fmt.Sprint(tc.want) {
			t.Errorf("%+v: got %v, want %v", tc.cfg, got, tc.want)
		}
	}
}

func TestROCmDeviceList(t *testing.T) {
	got, ok := ROCmDeviceList([]string{"8f420d8c3158e729"})
	if !ok || got != "GPU-8f420d8c3158e729" {
		t.Errorf("one = %q ok=%v", got, ok)
	}
	got, ok = ROCmDeviceList([]string{"8f420d8c3158e729", "944c357c72884a05"})
	if !ok || got != "GPU-8f420d8c3158e729,GPU-944c357c72884a05" {
		t.Errorf("two = %q ok=%v", got, ok)
	}
	if _, ok := ROCmDeviceList(nil); ok {
		t.Error("an empty list was named")
	}
	if _, ok := ROCmDeviceList([]string{"abc"}); ok {
		t.Error("a short id was named")
	}
	if _, ok := ROCmDeviceList([]string{"8F420D8C3158E729"}); ok {
		t.Error("an upper-case id was named")
	}
}

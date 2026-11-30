package util

import (
	"reflect"
	"testing"
)

// DropDeviceArg removes the device pair in either spelling, returns its name, and leaves the other arguments in order.
func TestDropDeviceArg(t *testing.T) {
	for _, flag := range []string{"-dev", "--device"} {
		args := []string{"-m", "model.gguf", "-ngl", "99", flag, "Vulkan1", "--port", "8080"}
		rest, device := DropDeviceArg(args)
		if device != "Vulkan1" {
			t.Errorf("DropDeviceArg device = %q, want Vulkan1", device)
		}
		want := []string{"-m", "model.gguf", "-ngl", "99", "--port", "8080"}
		if !reflect.DeepEqual(rest, want) {
			t.Errorf("DropDeviceArg(%v) = %v, want %v", args, rest, want)
		}
	}
}

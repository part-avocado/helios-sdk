package main

import (
	"syscall"
	"testing"
	"unsafe"
)

// addToUserPath adds a folder once, keeps the value's type and its
// unexpanded entries, and sees an entry written with %VARIABLES% as the folder.
func TestAddToUserPath(t *testing.T) {
	const name = "HeliosTestPath"
	var key syscall.Handle
	if err := syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, utf16("Environment"), 0, syscall.KEY_QUERY_VALUE|syscall.KEY_SET_VALUE, &key); err != nil {
		t.Fatal(err)
	}
	defer syscall.RegCloseKey(key)
	set := func(v string) {
		data := syscall.StringToUTF16(v)
		if r, _, _ := advapi32.NewProc("RegSetValueExW").Call(uintptr(key), uintptr(unsafe.Pointer(utf16(name))), 0, syscall.REG_EXPAND_SZ, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)*2)); r != 0 {
			t.Fatal(syscall.Errno(r))
		}
	}
	get := func() (string, uint32) {
		var typ, size uint32
		buf := make([]uint16, 1024)
		size = uint32(len(buf) * 2)
		if err := syscall.RegQueryValueEx(key, utf16(name), nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &size); err != nil {
			t.Fatal(err)
		}
		return syscall.UTF16ToString(buf), typ
	}
	defer advapi32.NewProc("RegDeleteValueW").Call(uintptr(key), uintptr(unsafe.Pointer(utf16(name))))
	t.Setenv("HELIOS_TEST_HOME", `C:\Users\ada`)

	set(`%HELIOS_TEST_HOME%\bin;C:\tools;`)
	if !addToUserPath(name, `C:\Program Files\Helios`) {
		t.Fatal("added nothing to a list without the folder")
	}
	if v, typ := get(); v != `%HELIOS_TEST_HOME%\bin;C:\tools;C:\Program Files\Helios` || typ != syscall.REG_EXPAND_SZ {
		t.Fatalf("got %q of type %d", v, typ)
	}
	if addToUserPath(name, `c:\program files\helios\`) {
		t.Fatal("added the folder a second time")
	}
	if addToUserPath(name, `C:\Users\ada\bin`) {
		t.Fatal(`added C:\Users\ada\bin, which %HELIOS_TEST_HOME%\bin already names`)
	}
}

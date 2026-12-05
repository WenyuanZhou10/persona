package node

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

func init() {
	// cmd.exe stays between the hook and Codex on Windows.
	codexHookShellParent = func(pid int) int {
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
		if err != nil {
			return 0
		}
		defer windows.CloseHandle(h)
		var info windows.PROCESS_BASIC_INFORMATION
		if windows.NtQueryInformationProcess(h, windows.ProcessBasicInformation, unsafe.Pointer(&info),
			uint32(unsafe.Sizeof(info)), nil) != nil {
			return 0
		}
		return int(info.InheritedFromUniqueProcessId)
	}
}

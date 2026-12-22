package duo

import (
	"fmt"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// stamp identifies the state of a file. It asks for the attributes only, which works
// while another program holds the file. changed is the last time its content or its
// attributes changed; ordinary tools do not set it back.
func stamp(path string) (id string, changed time.Time, err error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return "", changed, err
	}
	h, err := windows.CreateFile(name, windows.FILE_READ_ATTRIBUTES, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return "", changed, err
	}
	defer windows.CloseHandle(h)
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		return "", changed, err
	}
	var basic struct {
		Creation, Access, Write, Change windows.Filetime
		Attributes, _                   uint32
	}
	if err := windows.GetFileInformationByHandleEx(h, windows.FileBasicInfo, (*byte)(unsafe.Pointer(&basic)), uint32(unsafe.Sizeof(basic))); err != nil {
		return "", changed, err
	}
	return fmt.Sprint(info.VolumeSerialNumber, ":", info.FileIndexHigh, ":", info.FileIndexLow, ":", info.FileSizeHigh, ":", info.FileSizeLow, ":",
		basic.Write, ":", basic.Change, ":", basic.Attributes), time.Unix(0, basic.Change.Nanoseconds()), nil
}

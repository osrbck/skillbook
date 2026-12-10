package agentack

import (
	"bytes"
	"os"
	"syscall"
	"unsafe"
)

// openPty opens a pseudo-terminal: the side this program reads, and the side a child sees as
// its terminal.
func openPty() (master, slave *os.File, err error) {
	master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	name := make([]byte, 128)
	if err = ioctl(master, syscall.TIOCPTYGRANT, nil); err == nil {
		if err = ioctl(master, syscall.TIOCPTYUNLK, nil); err == nil {
			if err = ioctl(master, syscall.TIOCPTYGNAME, unsafe.Pointer(&name[0])); err == nil {
				name, _, _ = bytes.Cut(name, []byte{0})
				slave, err = os.OpenFile(string(name), os.O_RDWR|syscall.O_NOCTTY, 0)
			}
		}
	}
	if err != nil {
		master.Close()
		return nil, nil, err
	}
	return master, slave, nil
}

func ioctl(f *os.File, request uintptr, arg unsafe.Pointer) error {
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), request, uintptr(arg)); errno != 0 {
		return errno
	}
	return nil
}

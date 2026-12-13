//go:build unix

package vecstore

import (
	"os"

	"golang.org/x/sys/unix"
	"unsafe"
)

func mmap(fd *os.File, size int) ([]byte, error) {
	b, err := unix.Mmap(int(fd.Fd()), 0, size, unix.PROT_READ, unix.MAP_SHARED)
	if err != nil {
		return nil, err
	}
	// The vector file is read front-to-back on every query; tell the kernel.
	_ = unix.Madvise(b, unix.MADV_WILLNEED)
	return b, nil
}

func munmap(b []byte) error { return unix.Munmap(b) }

func unsafeF32(b []byte) []float32 {
	if len(b) == 0 {
		return nil
	}
	return unsafe.Slice((*float32)(unsafe.Pointer(&b[0])), len(b)/4)
}

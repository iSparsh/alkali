//go:build !unix

package vecstore

import (
	"errors"
	"os"
	"unsafe"
)

var errNoMmap = errors.New("vecstore: mmap unsupported on this platform")

func mmap(fd *os.File, size int) ([]byte, error) { return nil, errNoMmap }
func munmap(b []byte) error                      { return nil }

func unsafeF32(b []byte) []float32 {
	if len(b) == 0 {
		return nil
	}
	return unsafe.Slice((*float32)(unsafe.Pointer(&b[0])), len(b)/4)
}

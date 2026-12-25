//go:build !unix

package runner

import (
	"errors"
	"io"
	"os"
	"os/exec"
)

// console is unsupported on this OS; drover releases only linux and darwin.
type console struct{ term *os.File }

func (c *console) start(*exec.Cmd, io.Writer) (func() error, error) {
	return nil, errors.New("pty unsupported")
}

func (c *console) interrupted(*os.ProcessState) bool { return false }

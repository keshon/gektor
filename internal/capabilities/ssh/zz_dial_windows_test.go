package ssh

import (
	"net"
	"os"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWinsockDenialAndTimeoutStayUnclassified(t *testing.T) {
	for _, cause := range []error{windows.WSAEACCES, windows.WSAETIMEDOUT} {
		err := &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connectex", cause)}
		if got := dialFailure(t.Context(), err); got != err {
			t.Fatalf("classified %v as %T", cause, got)
		}
	}
}

package server

import (
	"io"
	"net"
	"testing"
	"testing/synctest"
	"time"
)

func TestForwardIdleRequiresSilenceInBothDirections(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		public, a := net.Pipe()
		phone, b := net.Pipe()
		defer public.Close()
		defer phone.Close()
		done := make(chan struct{})
		go func() {
			pipe(a, b, New(Config{}).cfg.IdleTimeout, &activity{})
			close(done)
		}()
		synctest.Wait()
		send := func(src, dst net.Conn) {
			t.Helper()
			go src.Write([]byte{42})
			var buf [1]byte
			if _, err := io.ReadFull(dst, buf[:]); err != nil || buf[0] != 42 {
				t.Fatalf("active stream closed: %v", err)
			}
			synctest.Wait()
		}
		time.Sleep(90 * time.Second)
		send(public, phone)
		time.Sleep(90 * time.Second)
		send(phone, public)
		time.Sleep(119 * time.Second)
		synctest.Wait()
		select {
		case <-done:
			t.Fatal("closed before two minutes of silence")
		default:
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Fatal("still open after two minutes of silence")
		}
	})
}

//go:build windows && (amd64 || arm64)

package wasapi

import (
	"testing"

	v "github.com/YHQY-Dev/velsonic"
)

// Close during endpoint negotiation must join both apartments without
// granting the replacement access to PCM, and must unblock Switch.
func TestCloseDuringSwitch(t *testing.T) {
	d := &Device{stop: make(chan struct{}), done: make(chan struct{}), switches: make(chan request), started: true, id: "A"}
	negotiating, release := make(chan struct{}), make(chan struct{})
	grants := make(chan string, 2)
	prepare := func(id string) (*session, error) {
		if id == "B" {
			close(negotiating)
			<-release
		}
		s := &session{info: Info{ID: id}, grant: make(chan bool), started: make(chan error, 1), stop: make(chan struct{}), done: make(chan error, 1)}
		go func() {
			if <-s.grant {
				grants <- id
				s.started <- nil
				<-s.stop
			}
			s.done <- nil
		}()
		return s, nil
	}
	ready := make(chan error, 1)
	go func() {
		defer close(d.done)
		if err := d.supervise(ready, prepare, nil); err != nil {
			t.Error(err)
		}
	}()
	if err := <-ready; err != nil {
		t.Fatal(err)
	}
	switched, closed := make(chan error, 1), make(chan error, 1)
	go func() { switched <- d.Switch("B") }()
	<-negotiating
	go func() { closed <- d.Close() }()
	<-d.stop
	close(release)
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
	if err := <-switched; err != v.ErrClosed {
		t.Fatal(err)
	}
	if len(grants) != 1 || <-grants != "A" || d.Info().ID != "A" {
		t.Fatal("cancelled client was started")
	}
}

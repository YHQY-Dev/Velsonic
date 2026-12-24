//go:build !ios && (amd64 || arm64)

package native

import (
	"errors"
	"sync"

	"github.com/ebitengine/purego"
)

// Open uses the system output Audio Queue. name must be empty. rate is the
// PCM stream rate and need not match the physical device rate.
func Open(name string, rate int) (*Device, error) {
	if name != "" {
		return nil, errors.New("native: macOS supports the default output only")
	}
	return newDevice(rate, func() (stream, error) {
		a, err := loadQueue()
		if err != nil {
			return nil, err
		}
		return openQueue(a, rate)
	})
}

var loadQueue = sync.OnceValues(func() (*queueAPI, error) {
	a := new(queueAPI)
	err := bind("/System/Library/Frameworks/AudioToolbox.framework/AudioToolbox", map[string]any{
		"AudioQueueNewOutput": &a.create, "AudioQueueAllocateBuffer": &a.allocate,
		"AudioQueueEnqueueBuffer": &a.enqueue, "AudioQueueStart": &a.start,
		"AudioQueueCreateTimeline": &a.timeline, "AudioQueueGetCurrentTime": &a.current,
		"AudioQueueDisposeTimeline": &a.freeTimeline, "AudioQueueDispose": &a.dispose,
	})
	if err == nil {
		a.callback = purego.NewCallback(recycle)
	}
	return a, err
})

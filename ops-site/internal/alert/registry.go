package alert

import (
	"fmt"
	"sync"
)

var (
	mu       sync.RWMutex
	channels = map[string]Channel{}
)

func Register(name string, ch Channel) {
	mu.Lock()
	defer mu.Unlock()
	channels[name] = ch
}

func getChannel(name string) (Channel, error) {
	mu.RLock()
	defer mu.RUnlock()
	ch, ok := channels[name]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrChannelNotFound, name)
	}
	return ch, nil
}

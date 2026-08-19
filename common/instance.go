package common

import (
	"os"
	"sync"
)

var (
	instanceID     string
	instanceIDOnce sync.Once
)

// GetInstanceID returns unique instance identifier (pod name or hostname)
func GetInstanceID() string {
	instanceIDOnce.Do(func() {
		// Priority 1: K8s pod name
		if podName := os.Getenv("HOSTNAME"); podName != "" {
			instanceID = podName
			return
		}
		// Priority 2: explicit instance ID
		if id := os.Getenv("INSTANCE_ID"); id != "" {
			instanceID = id
			return
		}
		// Fallback: hostname
		hostname, err := os.Hostname()
		if err == nil {
			instanceID = hostname
		} else {
			instanceID = "unknown"
		}
	})
	return instanceID
}

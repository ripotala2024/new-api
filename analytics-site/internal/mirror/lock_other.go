//go:build !linux
package mirror
import "errors"
func lockRoot(root string)(func(),error){return nil,errors.New("mirror serve requires Linux single-writer lock; use container")}

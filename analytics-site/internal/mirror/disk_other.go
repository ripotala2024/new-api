//go:build !linux
package mirror
func checkFree(path string)error{return nil}

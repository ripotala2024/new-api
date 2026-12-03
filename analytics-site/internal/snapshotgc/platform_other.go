//go:build !linux

package snapshotgc

import("errors";"os")
func metadata(os.FileInfo)(fileMeta,error){return fileMeta{},errors.New("snapshot GC requires Linux inode metadata")}
func checkMounts(string)error{return errors.New("snapshot GC requires Linux mount inventory")}

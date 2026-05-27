package main

import (
	"fmt"
	"os"
)

const Version = "0.1.0-dev"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println("benchmark", Version)
		return
	}
	fmt.Fprintln(os.Stderr, "usage: benchmark {run|view|prompts|version} ...")
	fmt.Fprintln(os.Stderr, "(WIP) phase 0 scaffold")
	os.Exit(2)
}

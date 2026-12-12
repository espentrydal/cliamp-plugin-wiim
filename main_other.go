//go:build !wasip1

package main

// The plugin runs only as a WASI module. This stub lets native tests build.
func main() {}

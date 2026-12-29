//go:build !windows

package main

func windevCodePages() (uint32, uint32, uint32) { return 0, 0, 0 }

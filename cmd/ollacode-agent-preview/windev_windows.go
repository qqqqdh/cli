package main

import "golang.org/x/sys/windows"

var windevKernel = windows.NewLazySystemDLL("kernel32.dll")

// windevCodePages returns the ANSI, console input and console output code pages.
// Console values are 0 when no console is attached.
func windevCodePages() (uint32, uint32, uint32) {
	acp, _, _ := windevKernel.NewProc("GetACP").Call()
	in, _, _ := windevKernel.NewProc("GetConsoleCP").Call()
	out, _, _ := windevKernel.NewProc("GetConsoleOutputCP").Call()
	return uint32(acp), uint32(in), uint32(out)
}

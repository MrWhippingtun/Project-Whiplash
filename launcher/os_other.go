//go:build !windows

package main

import (
	"fmt"
	"os"
)

func boost(int)               {}
func copyText(s string)       { fmt.Println("CODE", s) }
func message(title, s string) { fmt.Println("MESSAGE:", s) }
func exists(f string) bool    { _, err := os.Stat(f); return err == nil }

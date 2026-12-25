//go:build !windows

package main

import (
	"fmt"
	"os"
)

func protect(b []byte) ([]byte, error)   { return b, nil }
func unprotect(b []byte) ([]byte, error) { return b, nil }

// askLogin is for tests and development here: WHIPLASH_USER / WHIPLASH_PASS.
func askLogin(try func(user, pass string) error) bool {
	u, p := os.Getenv("WHIPLASH_USER"), os.Getenv("WHIPLASH_PASS")
	if u == "" {
		fmt.Println("Set WHIPLASH_USER and WHIPLASH_PASS to sign in.")
		return false
	}
	if err := try(u, p); err != nil {
		fmt.Println("MESSAGE:", err)
		return false
	}
	return true
}

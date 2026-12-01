//go:build !linux

package main

func subcommand([]string) bool { return false }

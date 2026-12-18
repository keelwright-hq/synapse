package main

import (
	"example.com/pkgname/go-client"
	"example.com/pkgname/store/v2"
)

func run() string {
	client.Do()
	store.Save()
	return client.Endpoint
}

func main() { _ = run() }

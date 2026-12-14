package main

import "log"

func main() {
	if err := runAndroidPhone(); err != nil {
		log.Fatal("Tau could not start its Android host.")
	}
}

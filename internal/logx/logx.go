package logx

import (
	"fmt"
	"time"
)

var Verbose bool

// ts returns the current time in the format "2006-01-02 15:04:05".
func ts() string {
	return time.Now().Format("2006-01-02 15:04:05")
}

// Infof logs an info message with the given format and arguments.
func Infof(format string, a ...interface{}) {
	pref := ts() + " "
	fmt.Printf(pref+format, a...)
}

// Debugf logs a debug message with the given format and arguments if Verbose is true.
func Debugf(format string, a ...interface{}) {
	if Verbose {
		pref := ts() + " "
		fmt.Printf(pref+format, a...)
	}
}

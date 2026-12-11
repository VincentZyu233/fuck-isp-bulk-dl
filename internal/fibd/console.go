package fibd

import (
	"fmt"
	"os"
	"runtime"
	"strings"
)

const (
	cReset   = "\x1b[0m"
	cCyan    = "\x1b[36m"
	cBlue    = "\x1b[34m"
	cGreen   = "\x1b[32m"
	cYellow  = "\x1b[33m"
	cRed     = "\x1b[31m"
	cMagenta = "\x1b[35m"
)

var colorEnabled = detectColor()

func detectColor() bool {
	if os.Getenv("NO_COLOR") != "" {
		return false
	}
	if strings.EqualFold(os.Getenv("TERM"), "dumb") {
		return false
	}
	fi, err := os.Stdout.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	if runtime.GOOS == "windows" && os.Getenv("WT_SESSION") == "" && os.Getenv("TERM") == "" {
		return false
	}
	return true
}

func paint(text, color string) string {
	if !colorEnabled {
		return text
	}
	return color + text + cReset
}

func emit(emoji, tag, msg, color string) {
	fmt.Printf("%s %s %s\n", emoji, paint("["+tag+"]", color), msg)
}

func launch(tag, msg string)      { emit("🚀", tag, msg, cMagenta) }
func info(tag, msg string)        { emit("ℹ️", tag, msg, cCyan) }
func planLog(tag, msg string)     { emit("🗓️", tag, msg, cMagenta) }
func downloadLog(tag, msg string) { emit("📥", tag, msg, cBlue) }
func netLog(tag, msg string)      { emit("🌐", tag, msg, cBlue) }
func statsLog(tag, msg string)    { emit("📊", tag, msg, cGreen) }
func okLog(tag, msg string)       { emit("✅", tag, msg, cGreen) }
func warnLog(tag, msg string)     { emit("⚠️", tag, msg, cYellow) }
func errorLog(tag, msg string)    { emit("❌", tag, msg, cRed) }
func byeLog(tag, msg string)      { emit("👋", tag, msg, cMagenta) }

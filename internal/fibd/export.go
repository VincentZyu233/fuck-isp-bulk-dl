package fibd

// 对外暴露的日志函数，供 cmd 入口使用；内部实现仍在 console.go。

func Launch(tag, msg string)   { launch(tag, msg) }
func Info(tag, msg string)     { info(tag, msg) }
func StatsLog(tag, msg string) { statsLog(tag, msg) }
func WarnLog(tag, msg string)  { warnLog(tag, msg) }
func ErrorLog(tag, msg string) { errorLog(tag, msg) }
func OKLog(tag, msg string)    { okLog(tag, msg) }
func ByeLog(tag, msg string)   { byeLog(tag, msg) }

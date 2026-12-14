package gateway

import (
	"regexp"
	"strings"
)

// readCommands lists built-in read-only diagnostic commands. A danger regex
// routes matching invocations to approval; nil accepts any arguments.
var readCommands = map[string]*regexp.Regexp{
	"cat": nil, "tac": nil, "head": nil, "tail": nil, "less": nil, "more": nil,
	"zcat": nil, "zless": nil, "bzcat": nil, "zgrep": nil,
	"grep": nil, "egrep": nil, "fgrep": nil, "rg": nil,
	"ls": nil, "dir": nil, "vdir": nil, "stat": nil, "file": nil,
	"realpath": nil, "readlink": nil, "basename": nil, "dirname": nil, "pwd": nil,
	"wc": nil, "sort": nil, "uniq": nil, "cut": nil,
	"du": nil, "df": nil, "free": nil, "uptime": nil, "w": nil, "who": nil, "whoami": nil,
	"id": nil, "groups": nil, "users": nil, "last": nil, "lastb": nil, "lastlog": nil,
	"date": nil, "cal": nil, "uname": nil, "hostname": nil, "nproc": nil,
	"env": nil, "printenv": nil, "locale": nil,
	"ps": nil, "top": nil, "htop": nil, "vmstat": nil, "iostat": nil, "mpstat": nil, "pidstat": nil,
	"sar": nil, "sensors": nil, "lscpu": nil, "lspci": nil, "lsusb": nil, "lsblk": nil, "blkid": nil,
	"lshw": nil, "dmidecode": nil, "lsof": nil, "fuser": nil, "dmesg": nil,
	"netstat": nil, "ss": nil, "ifconfig": nil,
	"ping": nil, "ping6": nil, "traceroute": nil, "tracepath": nil, "mtr": nil,
	"nslookup": nil, "dig": nil, "host": nil, "getent": nil,
	"journalctl": regexp.MustCompile(`--vacuum`),
	"loginctl":    regexp.MustCompile(`\b(kill-session|kill-user|terminate-session|terminate-user|lock-session|unlock-session|reboot|poweroff|halt|suspend|hibernate|hybrid-sleep)\b`),
	"systemctl":   regexp.MustCompile(`\b(start|stop|restart|reload|try-restart|enable|disable|reenable|mask|unmask|kill|reset-failed|set-environment|edit|isolate|switch-root|daemon-reload|hibernate|hybrid-sleep|suspend|reboot|poweroff|halt|kexec|default|rescue|emergency)\b`),
	"service":     regexp.MustCompile(`\b(start|stop|restart|reload|force-reload)\b`),
	"ip":          regexp.MustCompile(`\b(add|del|delete|set|replace|change|flush)\b`),
	"route":       regexp.MustCompile(`\b(add|del|delete|change)\b`),
	"arp":         regexp.MustCompile(`\s-d\b`),
	"mount":       regexp.MustCompile(`\s`),
	"find":        regexp.MustCompile(`-(exec|execdir|ok|okdir|delete|fprint|fprintf|fls)`),
	"docker":      regexp.MustCompile(`\b(run|exec|create|start|stop|restart|kill|rm|rmi|build|pull|push|commit|tag|cp|export|import|rename|update|prune|load|save)\b`),
	"git":         regexp.MustCompile(`\b(commit|push|pull|fetch|merge|rebase|checkout|switch|restore|add|rm|mv|apply|cherry-pick|clean|reset|stash|clone|init|gc|prune|reflog)\b|branch\s+-[dDmM]|remote\s+(add|remove|rm|set-url|rename|update|prune)`),
	"curl":        regexp.MustCompile(`(-d\b|--data\b|--data-binary|--data-raw|--form\b|-F\b|--upload-file|-T\b|--request\s+(POST|PUT|DELETE|PATCH)|-X\s*(POST|PUT|DELETE|PATCH)|--output|-o\b|--remote-name|-O\b|--cookie-jar)`),
	"wget":        regexp.MustCompile(`(--output-document|-O\b|--post-data|--post-file|--method\s*(POST|PUT|DELETE|PATCH)|-P\b)`),
	"kubectl":     regexp.MustCompile(`\b(apply|create|delete|edit|patch|replace|scale|set|run|exec|attach|cp|rollout|drain|cordon|uncordon|expose|port-forward|label|annotate|taint)\b`),
	"type":        nil, "tree": nil, "ver": nil, "systeminfo": nil, "tasklist": nil,
	"ipconfig":    nil, "tracert": nil, "where": nil, "quser": nil, "qwinsta": nil,
	"driverquery": nil, "getmac": nil,
	"sc":     regexp.MustCompile(`\b(start|stop|delete|create|config|failure)\b`),
	"icacls": regexp.MustCompile(`/(grant|deny|remove|setowner|setintegritylevel|reset|save|restore)`),
}

func readOnlyCommand(command string) bool {
	if command == "" || len(command) > 4096 {
		return false
	}
	if strings.ContainsAny(command, "\n\r|;&><`$") {
		return false
	}
	fields := strings.Fields(command)
	if len(fields) == 0 {
		return false
	}
	name := fields[0]
	if strings.HasPrefix(strings.ToLower(name), "get-") {
		return true
	}
	danger, known := readCommands[name]
	if !known {
		return false
	}
	return danger == nil || !danger.MatchString(command)
}

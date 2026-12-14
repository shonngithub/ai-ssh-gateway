package gateway

import (
	"strings"
	"testing"
)

func TestReadOnlyCommandClassification(t *testing.T) {
	reads := []string{
		"uptime", "df -h", "free -h", "hostname", "ps aux", "ps -ef",
		"cat /etc/hosts", "grep root /etc/passwd", "tail -n 20 /var/log/syslog",
		"docker ps", "docker logs -n 20 app", "docker stats --no-stream",
		"git status", "git log --oneline -5", "git diff", "git branch",
		"systemctl status ssh", "systemctl", "journalctl -u ssh -n 50",
		"ss -tlnp", "netstat -tlnp", "ip addr", "ip route", "ip -s link",
		"curl -s http://localhost:8080/health", "find /var/log -name '*.log'",
		"ls -la /tmp", "mount", "service ssh status", "loginctl",
		"kubectl get pods", "kubectl logs app", "kubectl describe node",
		"wc -l /etc/passwd", "sort /etc/hosts", "uniq -c /etc/hosts", "cut -d: -f1 /etc/passwd",
		"sc query", "sc qc", "arp -a", "route print",
		"type C:\\logs\\app.log", "dir C:\\", "ipconfig", "tasklist", "systeminfo",
		"Get-Process", "Get-Service", "Get-EventLog System -Newest 10",
		" ping", "uptime ",
	}
	approval := []string{
		"", "   ", "sudo cat /etc/shadow", "rm -rf /tmp/x", "mkdir /tmp/x",
		"uptime; hostname", "uptime | hostname", "cat a > b", "cat a >> b",
		"echo $(whoami)", "echo `whoami`", "cat a && cat b", "ls &",
		"hostname\nuptime", "echo $HOME",
		"systemctl restart ssh", "systemctl start x",
		"ip link set eth0 down", "ip addr add 1.2.3.4/24 dev eth0",
		"docker rm app", "docker run alpine", "git commit -m x", "git push",
		"git pull", "git remote add origin x", "git branch -d old",
		"find / -exec ls", "find . -delete",
		"curl -d '{}' http://x", "curl -X POST http://x", "curl -o /etc/f http://x",
		"wget -O /etc/f http://x", "kubectl delete pod x", "kubectl apply -f x.yaml",
		"mount /dev/sda1 /mnt", "service ssh restart", "journalctl --vacuum-time=1s",
		"loginctl reboot", "arp -d 10.0.0.1", "sc config x start= auto",
		"route add default gw 10.0.0.1", "unknown-command --flag", "sed -i 's/a/b/' f",
		strings.Repeat("a", 5000),
	}
	for _, command := range reads {
		if !readOnlyCommand(command) {
			t.Errorf("read-only command %q requires approval", command)
		}
	}
	for _, command := range approval {
		if readOnlyCommand(command) {
			t.Errorf("command %q was classified read-only", command)
		}
	}
}

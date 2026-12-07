// OS check done by rtaskmgr itself (OQT-323, 2026-11-16 decision: the check
// standard moves into rtaskmgr; DevOps' mk119_service_check.sh is only the answer
// sheet while the rows are ported).
//
// What runs on the server is read-only commands, sent as the command line of one
// SSH session — nothing is uploaded. They are the same commands the script uses,
// so a row can be compared with the script's row; every decision (which value,
// which colour, which rows a role skips) is made in Go, in internal/oscheck.
//
// Credentials are never in this binary. They are read at run time from the
// server's own configuration (MariaDB root: the Liz startup.sh; Redis: redis.conf
// requirepass; ClickHouse: users.xml), kept in memory, and handed to the commands
// through the session's stdin → environment (MYSQL_PWD, REDISCLI_AUTH) or a
// process-substitution pipe (clickhouse-client --config-file <(…)): never on a
// command line, never on disk, never in a log or a result.
package monitor

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"regexp"
	"strings"
	"time"

	"rtaskmgr/internal/host"
	"rtaskmgr/internal/oscheck"
)

// NativeCheckResult is one server's run of the built-in check.
type NativeCheckResult struct {
	HostID     string `json:"hostId"`
	HostName   string `json:"hostName"`
	OK         bool   `json:"ok"`
	ErrKind    string `json:"errKind,omitempty"`
	Err        string `json:"err,omitempty"`
	Via        string `json:"via,omitempty"`
	Elevation  string `json:"elevation,omitempty"`
	LizType    string `json:"lizType,omitempty"`
	StartedAt  int64  `json:"startedAt"`
	DurationMs int64  `json:"durationMs"`
	Lang       string `json:"lang"`
	// Notes are non-fatal: a credential that could not be found, so the rows that
	// need it read "Verification failed".
	Notes []string `json:"notes,omitempty"`
}

// secrets is what was read from the server's configuration. Never logged.
type nativeSecrets struct {
	mysql, redis, clickhouse string
}

var (
	mysqlRootRe   = regexp.MustCompile(`-u\s*root\s+(?:--password=|-p)("[^"]*"|'[^']*'|[^\s"'` + "`" + `)]+)`)
	requirepassRe = regexp.MustCompile(`(?m)^\s*requirepass\s+("[^"]*"|\S+)`)
	nativeLineRe  = regexp.MustCompile(`^([VCNM])\|`)
)

// RunNativeCheck runs the built-in check on h and returns the parsed rows as a Report.
func (m *Manager) RunNativeCheck(ctx context.Context, h host.Host, resolve HostResolver, lang string, timeoutSec int, ev OSCheckEvent) (res NativeCheckResult, rep *oscheck.Report) {
	if ev == nil {
		ev = func(string, string) {}
	}
	if !osCheckLangs[lang] {
		lang = "ko"
	}
	if timeoutSec <= 0 {
		timeoutSec = 600
	}
	res = NativeCheckResult{HostID: h.ID, HostName: h.Name, StartedAt: time.Now().UnixMilli(), Lang: lang}
	defer func() { res.DurationMs = time.Now().UnixMilli() - res.StartedAt }()
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	defer cancel()
	fail := func(kind string, err error) (NativeCheckResult, *oscheck.Report) {
		switch {
		case ctx.Err() == context.DeadlineExceeded:
			kind, err = OSCheckErrTimeout, fmt.Errorf("시간 초과: %d초 안에 끝나지 않았습니다", timeoutSec)
		case ctx.Err() != nil:
			kind, err = OSCheckErrCancelled, fmt.Errorf("사용자가 중단했습니다")
		}
		res.ErrKind, res.Err = kind, err.Error()
		ev("error", res.Err)
		return res, nil
	}

	ev("connect", "접속 중")
	cctx, ccancel := context.WithTimeout(ctx, 45*time.Second)
	sh, err := m.OpenOneShot(cctx, h, resolve)
	ccancel()
	if err != nil {
		return fail(OSCheckErrConnect, fmt.Errorf("접속 실패: %v", err))
	}
	defer sh.Close()
	res.Via = sh.Via
	switch {
	case sh.Root:
		res.Elevation = "root"
	case sh.Sudo:
		res.Elevation = "sudo"
	default:
		return fail(OSCheckErrPrivilege, fmt.Errorf("root 권한이 필요합니다: %s 계정이 root 가 아니고 sudo 도 안 됩니다 (sudo 설정 필요)", h.User))
	}

	// 1) role and credentials (read as root; contents stay in this process)
	ev("prepare", "역할·접속 정보 확인")
	out, err := sh.Run(ctx, nativePrepScript)
	if err != nil && !strings.Contains(out, "LIZ|") {
		return fail(OSCheckErrConnect, fmt.Errorf("사전 확인 실패: %v", err))
	}
	pv := parseNativeLines(out).V
	if pv["liz_dir"] != "yes" {
		return fail(OSCheckErrNoLiz, fmt.Errorf("/usr/local/liz 가 없습니다 (MK119 서버가 아님)"))
	}
	res.LizType = pv["liz_type"]
	sec := nativeSecrets{
		mysql:      mysqlRootPassword(pv["startup_root_lines"]),
		redis:      redisPassword(pv["redis_conf"]),
		clickhouse: clickhousePassword(pv["ch_users"]),
	}
	flags := oscheck.RoleFlagsFor(res.LizType)
	if (flags.MariaDB || flags.Galera) && sec.mysql == "" {
		res.Notes = append(res.Notes, "MariaDB root 접속 정보를 서버 설정(/usr/local/liz/startup.sh)에서 찾지 못했습니다")
	}
	if flags.ClickHouse && pv["ch_users"] != "" && sec.clickhouse == "" {
		res.Notes = append(res.Notes, "ClickHouse 비밀번호를 users.xml 에서 찾지 못했습니다 (빈 비밀번호로 시도)")
	}

	// 2) collection: one session, secrets on stdin
	ev("run", "점검 명령 실행 중")
	script := NativeCollectScript(flags)
	input := sec.mysql + "\n" + sec.redis + "\n" + html.EscapeString(sec.clickhouse) + "\n"
	stdout, _, err := sh.runInput(ctx, script, input)
	if ctx.Err() != nil {
		return fail(OSCheckErrCancelled, err)
	}
	raw := parseNativeLines(stdout)
	if raw.V["done"] != "1" {
		return fail(OSCheckErrScript, fmt.Errorf("점검 명령이 끝까지 돌지 않았습니다: %v", err))
	}
	raw.LizType = res.LizType
	raw.V["mysql_pw"] = presence(sec.mysql)
	raw.V["redis_pw"] = presence(sec.redis)
	raw.V["ch_pw"] = presence(sec.clickhouse)
	items, mods := oscheck.NativeItems(raw, lang)
	rep = oscheck.NewReport(raw.V["hostname"], oscheck.RoleName(res.LizType), raw.V["today_iso"], items, mods)
	rep.StartTime = raw.V["now_time"]
	rep.Lang = lang
	rep.CollectedAt = raw.V["now_rfc3339"]
	rep.MachineID, rep.MachineIDErr = machineID(raw.V)
	rep.Details = oscheck.NativeDetails(raw)
	res.OK = true
	ev("done", fmt.Sprintf("완료 (%d항목)", len(items)))
	return res, rep
}

// parseNativeLines reads the collector's output: V|name|b64 values, N|… NICs,
// M|… modules. Anything else (stray command output) is ignored.
func parseNativeLines(out string) oscheck.NativeRaw {
	raw := oscheck.NativeRaw{V: map[string]string{}}
	dec := func(s string) string {
		b, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return ""
		}
		return string(b)
	}
	sc := bufio.NewScanner(strings.NewReader(out))
	sc.Buffer(make([]byte, 0, 64*1024), 64*1024*1024)
	for sc.Scan() {
		l := strings.TrimRight(sc.Text(), "\r")
		if !nativeLineRe.MatchString(l) {
			continue
		}
		f := strings.Split(l, "|")
		switch f[0] {
		case "V":
			if len(f) == 3 {
				raw.V[f[1]] = dec(f[2])
			}
		case "N":
			if len(f) == 5 {
				raw.NICs = append(raw.NICs, oscheck.NativeNIC{Name: dec(f[1]), Speed: dec(f[2]), Link: dec(f[3]), IPv6Line: dec(f[4])})
			}
		case "M":
			if len(f) == 5 {
				raw.Dirs = append(raw.Dirs, oscheck.NativeModuleDir{Name: dec(f[1]), Version: dec(f[2]), Active: dec(f[3]), Port: dec(f[4])})
			}
		}
	}
	return raw
}

func unquote(s string) string {
	if len(s) >= 2 && (s[0] == '"' && s[len(s)-1] == '"' || s[0] == '\'' && s[len(s)-1] == '\'') {
		return s[1 : len(s)-1]
	}
	return s
}

func mysqlRootPassword(lines string) string {
	if m := mysqlRootRe.FindStringSubmatch(lines); m != nil {
		return unquote(m[1])
	}
	return ""
}

func redisPassword(conf string) string {
	ms := requirepassRe.FindAllStringSubmatch(conf, -1)
	if len(ms) == 0 {
		return ""
	}
	return unquote(ms[len(ms)-1][1])
}

// clickhousePassword finds users/default/password in users.xml and its users.d
// overrides (later files win), skipping comments — the stock users.xml carries an
// example password inside a comment.
func clickhousePassword(files string) string {
	pw := ""
	for _, doc := range strings.Split(files, "\x01") {
		d := xml.NewDecoder(strings.NewReader(doc))
		d.Strict = false
		var stack []string
		for {
			t, err := d.Token()
			if err != nil {
				if err != io.EOF {
					break
				}
				break
			}
			switch x := t.(type) {
			case xml.StartElement:
				stack = append(stack, x.Name.Local)
			case xml.EndElement:
				if len(stack) > 0 {
					stack = stack[:len(stack)-1]
				}
			case xml.CharData:
				n := len(stack)
				if n >= 3 && stack[n-1] == "password" && stack[n-2] == "default" && stack[n-3] == "users" {
					pw = strings.TrimSpace(string(x))
				}
			}
		}
	}
	return pw
}

// runInput executes script elevated with extra stdin lines after the sudo
// password (the collector reads its secrets from there).
func (o *OneShot) runInput(ctx context.Context, script, input string) (stdout, stderr string, err error) {
	sess, err := o.client.NewSession()
	if err != nil {
		return "", "", err
	}
	defer sess.Close()
	stop := context.AfterFunc(ctx, o.Close)
	defer stop()
	cmd := "bash -c " + shellQuote(script)
	in := input
	if !o.Root {
		in = o.password + "\n" + input
		cmd = "sudo -S -p '' bash -c " + shellQuote(script)
	}
	sess.Stdin = strings.NewReader(in)
	var ob, eb strings.Builder
	sess.Stdout, sess.Stderr = &ob, &eb
	err = sess.Run(cmd)
	return ob.String(), eb.String(), err
}

// nativePrepScript reads the role and the configuration the credentials live in.
const nativePrepScript = `out(){ printf 'V|%s|' "$1"; printf %s "$2" | base64 -w0; echo; }
if [ -d /usr/local/liz ]; then out liz_dir yes; echo "LIZ|ok"; else out liz_dir no; echo "LIZ|none"; exit 0; fi
out liz_type "$(tail -n 1 /usr/local/liz/liztype.conf 2>/dev/null | awk -F '= ' '{ print $NF }')"
out startup_root_lines "$(grep -h -E 'mysql.*-u *root' /usr/local/liz/startup.sh 2>/dev/null)"
out redis_conf "$(grep -h -E '^[[:space:]]*requirepass' /usr/local/liz/redis/redis.conf 2>/dev/null)"
out ch_users "$(for f in /etc/clickhouse-server/users.xml /etc/clickhouse-server/users.d/*.xml; do [ -r "$f" ] && cat "$f" && printf '\001'; done)"
`

// NativeCollectScript is the collection run for a role. Each block copies the
// script's commands (minus "sudo", which is moot as root, and minus the
// passwords); the values go back base64-encoded, one per line.
func NativeCollectScript(f oscheck.RoleFlags) string {
	var b strings.Builder
	b.WriteString(`IFS= read -r MYSQL_PWD; IFS= read -r REDISCLI_AUTH; IFS= read -r OSC_CHPW
export MYSQL_PWD REDISCLI_AUTH
exec </dev/null
chcfg(){ printf '<config><password>%s</password></config>' "$OSC_CHPW"; }
out(){ printf 'V|%s|' "$1"; printf %s "$2" | base64 -w0; echo; }
b64(){ printf %s "$1" | base64 -w0; }
out hostname "$(hostname 2>/dev/null || echo "unknown-host")"
# The script hard-codes "mysql", "server_vip" and the server_1..3 Kafka brokers.
# Where those do not exist (MariaDB 10.11+ ships only "mariadb"; hosts named
# server01..03/servervip) the same queries go to what this server does have.
OSC_MYSQL=mysql
if ! command -v mysql >/dev/null 2>&1; then
  if command -v mariadb >/dev/null 2>&1; then mysql(){ mariadb "$@"; }; OSC_MYSQL=mariadb; else OSC_MYSQL=none; fi
fi
out mysql_client "$OSC_MYSQL"
VIP=server_vip
if ! getent hosts server_vip >/dev/null 2>&1; then
  v=$(grep -m1 -oE 'mysql +-h *[^ ]+ +-u *root' /usr/local/liz/startup.sh 2>/dev/null | sed -E 's/.*-h *([^ ]+).*/\1/')
  [ -n "$v" ] && VIP=$v
fi
out vip_host "$VIP"
KB=server_1:9092,server_2:9093,server_3:9094
if ! getent hosts server_1 >/dev/null 2>&1; then
  a=$(grep -m1 -E '^advertised.listeners=' /usr/local/liz/kafka/config/server.properties 2>/dev/null | sed -E 's/^[^=]*=//' | tr ',' '\n' | grep -m1 -E '^PLAINTEXT://' | sed 's#PLAINTEXT://##')
  [ -n "$a" ] && KB=$a
fi
out kafka_bootstrap "$KB"
out today_iso "$(date '+%Y-%m-%d')"
out now_time "$(date '+%H:%M:%S')"
out now_rfc3339 "$(date '+%Y-%m-%dT%H:%M:%S%:z')"
if [ ! -e /etc/machine-id ]; then out machine_id_err missing
elif [ ! -r /etc/machine-id ]; then out machine_id_err unreadable
else out machine_id "$(head -c 256 /etc/machine-id | tr -d '[:space:]')"; fi
`)
	if f.OS {
		b.WriteString(nativeOSBlock)
	}
	if f.Opensource {
		if f.Keepalived {
			b.WriteString(nativeKeepalivedBlock)
		}
		b.WriteString(nativeKafkaBlock)
		if f.Galera {
			b.WriteString(nativeGaleraBlock)
		}
		if f.MariaDB {
			b.WriteString(nativeMariaDBBlock)
			b.WriteString(nativeLizBlock)
		}
		if f.ClickHouse {
			b.WriteString(nativeClickHouseBlock)
		}
		b.WriteString(nativeRedisBlock)
		if f.Sentinel {
			b.WriteString(nativeSentinelBlock)
		}
	}
	if f.Modules {
		b.WriteString(nativeModulesBlock)
	}
	b.WriteString("out done 1\n")
	return b.String()
}

const nativeOSBlock = `
out host_info "$(hostname 2>/dev/null || echo "hostname Verification failed")"
out os_version "$(cat /etc/os-release | egrep -i pretty_name | awk -F '=' '{ print $2 }' | tr -d '"' 2>/dev/null || echo "OS Version Verification failed")"
out kernel_version "$(uname -r 2>/dev/null || echo "Kernel Version Verification failed")"
out uptime_info "$(uptime | awk -F , '{ print $1 }' 2>/dev/null || echo "uptime Verification failed")"
out cpu_info "$(lscpu 2>/dev/null || echo "CPU Verification failed")"
out mem_info "$(free -mh 2>/dev/null || echo "Memory Verification failed")"
out mem_swap_info "$( (echo -e "SWAP(kB)\tPID\tCOMMAND"; for pid in /proc/[0-9]*; do if [ -r "$pid/status" ]; then swap=$(awk '/VmSwap/ { print $2 }' "$pid/status"); if [ "$swap" -gt 0 ] 2>/dev/null; then pname=$(tr '\0' ' ' < "$pid/cmdline" 2>/dev/null); [ -z "$pname" ] && pname=$(cat "$pid/comm" 2>/dev/null); echo -e "${swap}\t${pid##*/}\t${pname}"; fi; fi; done | sort -nr | head -n 30) 2>/dev/null || echo "Swap Memory Usage Verification failed")"
if [[ ! -r /etc/resolv.conf ]]; then out resolv_info ""; else out resolv_info "$(grep -E '^(nameserver|search|domain)' /etc/resolv.conf | grep -vE '^(#|\s*$)' 2>/dev/null)"; fi
out ulimit_info "$(ulimit -n 2>/dev/null || echo "ulimit Verification failed")"
out hosts_file_info "$(ls -l /etc/hosts 2>/dev/null || echo "hosts file Verification failed")"
out hosts_info "$(cat /etc/hosts 2>/dev/null || echo "hosts Verification failed")"
out df_th "$(df -Th)"
out firewall_info "$(firewall-cmd --list-all 2>/dev/null || echo "firewall-cmd Verification failed")"
out iptables_info "$(iptables -L 2>/dev/null || echo "iptables Verification failed")"
out iptables_nat_info "$(iptables -t nat -L -n -v 2>/dev/null || echo "iptables Verification failed")"
out route_info "$(route -n 2>/dev/null || echo "route Verification failed")"
out ntp_info "$(chronyc sources -v 2>/dev/null || echo "chrony Verification failed")"
out ntp_connect_info "$(chronyc sources -v | egrep -A10 '=====' | egrep '^\^[*+]' 2>/dev/null || echo "chrony Verification failed")"
out ntp_setting "$(cat /etc/chrony.conf 2>/dev/null || echo "chrony Setting Verification failed")"
for nic in $(ls /sys/class/net | grep -v lo); do
  speed=$(cat "/sys/class/net/$nic/speed" 2>/dev/null || echo "unknown")
  link_status=$(cat "/sys/class/net/$nic/operstate" 2>/dev/null || echo "unknown")
  ipv6_line=$(nmcli device show "$nic" 2>/dev/null | grep -i 'IP6.ADDRESS' | head -n 1)
  echo "N|$(b64 "$nic")|$(b64 "$speed")|$(b64 "$link_status")|$(b64 "$ipv6_line")"
done
out fd_total_count "$(find /proc/[0-9]*/fd -maxdepth 1 | wc -l 2>/dev/null || echo "FD TOTAL COUNT Verification failed")"
out fd_top20 "$(find /proc/[0-9]*/fd -maxdepth 1 2>/dev/null | awk -F'/' '{count[$3]++} END {for (p in count) print p, count[p]}' | sort -rn -k2 | head -n 20 | while read pid fd_count; do pname=$(systemctl status $pid 2>/dev/null | grep "●" | awk '{print $2}'); if [[ -z "$pname" ]]; then pname=$(cat /proc/$pid/comm 2>/dev/null || echo "unknown"); fi; printf "PID: %-7s | NAME: %-30s | fd count: %d\n" "$pid" "$pname" "$fd_count"; done)"
`

const nativeKeepalivedBlock = `
out keepalived_version "$(keepalived -version 2>&1 | head -1 2>/dev/null)"
out keepalived_status "$(systemctl is-active keepalived 2>/dev/null)"
out keepalived_time "$( { time /usr/libexec/keepalived/mariadb-check.sh; } 2>&1 )"
out keepalived_message_file_brith "$(stat /var/log/messages | tail -n -1 | awk -F ': ' '{ print $2 }' | awk '{ print $1 }')"
out keepalived_restart_count "$(egrep -c '\(VI_1\) removing VIPs' /var/log/messages)"
out keepalived_setting "$(cat /etc/keepalived/keepalived.conf 2>/dev/null)"
out keepalived_find_file "$(for file in /usr/libexec/keepalived/*.sh; do echo "========== ${file} =========="; cat "${file}"; echo "=========================================================="; echo ""; done)"
`

const nativeKafkaBlock = `
out kafka_version "$(/usr/local/liz/kafka/bin/kafka-topics.sh --version | awk -F'(' '{ print $1 }')"
out kafka_status "$(systemctl is-active kafka 2>/dev/null)"
out kafka_brokers_info "$(/usr/local/liz/zookeeper/bin/zkCli.sh -server localhost:2181 ls /liz-kafka/brokers/ids 2>&1 | tail -n 2 | head -n 1 2>/dev/null)"
out kafka_topic "$(/usr/local/liz/kafka/bin/kafka-topics.sh --list --bootstrap-server "$KB" 2>/dev/null)"
out kafka_checkvalue_role "$(/usr/local/liz/kafka/bin/kafka-topics.sh --bootstrap-server "$KB" --topic liz.checkvalue.topic --describe 2>/dev/null)"
out kafka_retention_config "$(grep -i '^log.retention.hours=' /usr/local/liz/kafka/config/server.properties | awk -F '=' '{ print $2 }' 2>/dev/null | tr -d ' ')"
out kafka_topic_line "$(/usr/local/liz/kafka/bin/kafka-topics.sh --bootstrap-server "$KB" --describe --topic liz.checkvalue.topic 2>/dev/null | head -1)"
out kafka_consumer_leader "$(/usr/local/liz/kafka/bin/kafka-consumer-groups.sh --bootstrap-server "$KB" --group kafka.consumer.group.liz.loader --describe 2>/dev/null)"
out kafka_consumer "$(/usr/local/liz/kafka/bin/kafka-consumer-groups.sh --bootstrap-server "$KB" --describe --all-groups 2>/dev/null)"
`

const nativeGaleraBlock = `
out galera_status "$(systemctl is-active garb 2>/dev/null)"
out galera_info "$(mysql -h "$VIP" -u root -e "show status like 'wsrep%';" 2>/dev/null | grep -E "wsrep_local_state_comment|wsrep_cluster_size|wsrep_cluster_status|wsrep_connected" 2>/dev/null)"
nodes=$(awk -F '="' '/GALERA_NODES=/ {print $2}' /etc/sysconfig/garb | tr -d '"')
last_node=$(echo "$nodes" | awk -F ',' '{print $NF}')
port=$(echo "$last_node" | awk -F ':' '{print $2}')
out galera_listen_port "$(netstat -antpo | egrep "$port")"
`

const nativeMariaDBBlock = `
out mariadb_version "$(mysql -u root -B -N -e "select version();" 2>/dev/null)"
out mariadb_status "$(systemctl is-active mariadb 2>/dev/null)"
out mariadb_role "$(mysql -u root -D liz -B -N -e "SELECT CASE VARIABLE_VALUE WHEN '1' THEN 'Joining' WHEN '2' THEN 'Donor/Desynced' WHEN '3' THEN 'Joined' WHEN '4' THEN 'Synced' ELSE 'Unknown' END AS cluster_status FROM information_schema.global_status WHERE VARIABLE_NAME = 'wsrep_local_state';")"
out mariadb_acl "$(mysql -u root -e "select Host, User from mysql.user;" 2>/dev/null)"
out mariadb_timeout "$(mysql -u root -B -N -e "show status where variable_name in ('max_used_connections', 'aborted_clients', 'aborted_connects', 'threads_connected', 'connections');" 2>/dev/null)"
out mariadb_max_connection "$(mysql -u root -B -N -e "show variables like 'max_connections';" 2>/dev/null)"
out mariadb_process_list "$(mysql -u root -e "show processlist" | wc -l 2>/dev/null)"
out mariadb_sleep_list "$(mysql -u root -e "SELECT * FROM INFORMATION_SCHEMA.PROCESSLIST WHERE TIME > 60 and command != 'Sleep';" 2>/dev/null)"
mariadb_dir_filter=$(egrep -v '#' /etc/my.cnf.d/server.cnf | egrep -i datadir | awk -F'=' '{ print $NF }' | xargs)
out mariadb_dir_check "$(ls -al "$mariadb_dir_filter")"
out mariadb_wsrep_status "$(mysql -u root -B -N -e "SHOW GLOBAL STATUS LIKE 'wsrep_incoming_addresses';" 2>/dev/null)"
`

const nativeLizBlock = `
out connect_string_list "$(mysql -h "$VIP" -u root -e "SELECT name, value FROM liz.liz_config WHERE name LIKE '%connect.string%';" -B -N 2>/dev/null)"
out active_device_check "$(mysql -u root -D liz -B -N -e "select count(*) from liz.device where enable_monitor=1 and flag=1;" 2>/dev/null)"
out active_checkpoint_check "$(mysql -u root -D liz -B -N -e "select count(*) from liz.checkpoint where enable_monitor=1 and flag=1;" 2>/dev/null)"
out alarm_policy_enable_action_check "$(mysql -u root -D liz -B -N -e "select ap.id, count(ap.id) from alarm_policy ap join alarm_policy_procedure app on ap.id = app.alarm_policy_id where ap.enable_action = 1 and app.integrated_control_id is not null or device_control_id is not null and ap.flag != -1 group by ap.id;" 2>/dev/null)"
out checkpoint_time_to_live_count "$(mysql -u root -D liz -B -N -e "select count(*) from liz.checkpoint where checkpoint.time_to_live = 1 and flag = 1 and enable_monitor = 1;" 2>/dev/null)"
out checkpoint_time_to_live_list "$(mysql -u root -D liz -B -N -e "select name from liz.checkpoint where checkpoint.time_to_live = 1 and flag = 1 and enable_monitor = 1;" 2>/dev/null)"
out device_interface_type "$(mysql -u root -D liz -B -N -e "SELECT dt.name AS device_type_name, COUNT(*) AS device_count FROM device d JOIN device_type dt ON d.device_type_id = dt.id GROUP BY dt.name;" 2>/dev/null)"
out device_type "$(mysql -u root -D liz -B -N -e "select count(*) from device_type;" 2>/dev/null)"
out support_device_driver "$(mysql -u root -D liz -B -N -e "select count(*) from support_device_driver;" 2>/dev/null)"
out alarm_count "$(mysql -u root -D liz -B -N -e "SELECT TABLE_ROWS FROM information_schema.tables WHERE TABLE_SCHEMA = 'liz' AND TABLE_NAME = 'alarm';")"
out interval_checkpoint "$(mysql -u root -D liz -B -N -e "select c.check_interval, count(*) from checkpoint c, device d where c.device_id = d.id and c.flag = 1 and d.flag = 1 and d.enable_monitor = 1 and c.enable_monitor = 1 group by c.check_interval;" 2>/dev/null)"
out logging_interval_checkpoint "$(mysql -u root -D liz -B -N -e "select c.keep_interval, count(*) from checkpoint c, device d where c.device_id = d.id and c.flag = 1 and d.flag = 1 and d.enable_monitor = 1 and c.enable_monitor = 1 group by c.keep_interval;" 2>/dev/null)"
for sev in 1:normal 2:warning 3:minor 4:critical 5:fatal; do
  out "${sev#*:}_event_alarm" "$(mysql -u root -D liz -B -N -e "select count(*) from alarm a1 inner join device a2 on a2.id = a1.device_id and a1.alarm_severity_id = ${sev%%:*} and a1.reg_date >= date_format(now() - INTERVAL 1 MONTH, '%Y-%m-01 00:00:00') and a1.reg_date <= date_format(last_day(now() - interval 1 month), '%Y-%m-%d 23:59:59');" 2>/dev/null || echo "${sev#*:} event alarm 조회 실패")"
done
for ch in SMS:liz_sms EMAIL:liz_email KATOK:liz_katok SLACK:liz_slack; do
  out "count_${ch%%:*}" "$(mysql -u root -D liz -e "SELECT '${ch%%:*}' AS type, COUNT(*) total, COUNT(CASE WHEN result = 1 THEN 1 END) success, COUNT(CASE WHEN result = 0 THEN 1 END) fail FROM ${ch#*:};")"
done
out device_control_count "$(mysql -u root -D liz -B -N -e "select count(*) from device_control_log where result = 1 and log_date >= date_format(now() - INTERVAL 1 MONTH, '%Y-%m-01 00:00:00') and log_date <= date_format(last_day(now() - interval 1 month), '%Y-%m-%d 23:59:59');")"
out mariadb_meta_data_information "$(mysql -u root -D liz -e "SELECT table_name, TABLE_ROWS, ROUND((data_length + index_length) / 1024 / 1024, 2) AS total_mb FROM information_schema.tables WHERE (table_schema = 'liz' AND table_name IN ('alarm', 'control_schedule_log', 'daily_stats', 'device_control_log', 'device_event_log', 'device_power_usage', 'liz_api_log', 'liz_snmp_api_log', 'operational_data_log', 'pue_log'));")"
out mariadb_api_enable_cache_specify_rule "$(mysql -u root -D liz -B -N -e "SELECT value FROM liz.liz_config WHERE name = 'api.enable.cache.specify.rule';")"
out mariadb_failover_count "$(mysql -u root -D liz -B -N -e "SELECT COUNT(*) FROM liz_log WHERE log LIKE '%Failover proceeds due to the%' AND log_date >= DATE_FORMAT(NOW(), '%Y-%m-01 00:00:00') AND log_date <= DATE_FORMAT(LAST_DAY(NOW()), '%Y-%m-%d 23:59:59');")"
`

const nativeClickHouseBlock = `
chq(){ clickhouse-client --config-file <(chcfg) --host $(hostname) -q "$1" 2>/dev/null; }
out clickhouse_status "$(systemctl is-active clickhouse-server 2>/dev/null)"
out clickhouse_version "$(clickhouse-server --version)"
out clickhouse_engine_rows "$(chq "SELECT database, name, engine FROM system.tables WHERE database = 'liz';")"
out clickhouse_max_threads "$(chq "SELECT name, value FROM system.settings WHERE name = 'max_threads';")"
out clickhouse_cpu_limit "$(systemctl show clickhouse-server | egrep -i 'CPUQuotaPerSecUSec|CPUUsageNSec|CPUAccounting')"
out clickhouse_cluster_size "$(chq "SELECT count(DISTINCT host_address) AS cluster_size FROM system.clusters;")"
out clickhouse_db_list "$(chq "SHOW DATABASES")"
out clickhouse_table_list "$(chq "SHOW TABLES FROM liz")"
out clickhouse_daily_data_size "$(chq "SELECT partition, count() as number_of_parts, formatReadableSize(sum(bytes)) as sum_size FROM system.parts WHERE active AND database = 'liz' AND table = 'checkvalue' GROUP BY partition ORDER BY partition;")"
out row_total_data_size "$(chq "SELECT sum(bytes) / 1024 / 1024 / 1024 as total_size_gb FROM system.parts WHERE active AND database = 'liz' AND table = 'checkvalue';")"
current_today=$(date '+%Y%m%d'); current_year_month=$(date '+%Y%m')
out clickhouse_today_checkpoint_count "$(chq "SELECT sum(rows) AS total_count FROM system.parts WHERE database = 'liz' AND table = 'checkvalue' AND active = 1 AND partition='${current_today}' ;")"
out clickhouse_monthly_checkpoint_count "$(chq "SELECT sum(rows) AS total_count FROM system.parts WHERE database = 'liz' AND table = 'checkvalue' AND active = 1 AND partition BETWEEN '${current_year_month}01' AND '${current_year_month}31';")"
out clickhouse_month_checkpoint_count "$(chq "SELECT sum(rows) / count(DISTINCT partition) AS daily_avg FROM system.parts WHERE database = 'liz' AND table = 'checkvalue' AND active = 1 AND partition BETWEEN '${current_year_month}01' AND '${current_year_month}31';")"
out clickhouse_dir_size_check "$(chq "SELECT * FROM system.disks;")"
`

const nativeRedisBlock = `
out redis_version "$(/usr/local/liz/redis/bin/redis-cli -p 5000 --version 2>/dev/null)"
out redis_status "$(systemctl is-active redis 2>/dev/null)"
out redis_port_check "$(netstat -ntlp 2>/dev/null | grep ":5000" )"
out redis_role "$(/usr/local/liz/redis/bin/redis-cli -p 5000 info 2>/dev/null | egrep -i role 2>/dev/null)"
out redis_info "$(/usr/local/liz/redis/bin/redis-cli -p 5000 info 2>/dev/null)"
`

// The sentinel has no password: REDISCLI_AUTH (the data port's) must not reach it.
const nativeSentinelBlock = `
out redis_sentinel_version "$(/usr/local/liz/redis/bin/redis-sentinel -v | awk -F'v=' '{ print $2 }' | awk '{ print $1 }' 2>/dev/null)"
out redis_sentinel_status "$(systemctl is-active redis-sentinel 2>/dev/null)"
out redis_sentinel_port_check "$(netstat -ntlp 2>/dev/null | grep ":26379")"
out redis_sentinel_role "$(env -u REDISCLI_AUTH /usr/local/liz/redis/bin/redis-cli -p 26379 info | tail -n 1 2>/dev/null)"
out redis_sentinel_info "$(env -u REDISCLI_AUTH /usr/local/liz/redis/bin/redis-cli -p 26379 info 2>/dev/null)"
`

// nativeModulesBlock reports every /usr/local/liz/liz* directory and the three
// external services; which of them is a module, and its name, is decided in Go.
const nativeModulesBlock = `
for dir in /usr/local/liz/liz*; do
  [[ -d "$dir" ]] || continue
  n=$(basename "$dir"); v=""; [[ -f "$dir/version" ]] && v=$(<"$dir/version")
  a=$(systemctl is-active "$n" 2>/dev/null || echo "Unknown")
  p=""; case "$n" in lizapi|lizadmin) p=$(grep -i 'port:' "$dir/config/application.yml" | awk -F: '{print $NF}' | head -n1 | tr -d ' ');; esac
  echo "M|$(b64 "$n")|$(b64 "$v")|$(b64 "$a")|$(b64 "$p")"
done
units=$(systemctl list-units --type=service)
for external in cas webop assetmanager; do
  if printf '%s\n' "$units" | grep -q "$external"; then
    case "$external" in
      cas) d=/usr/local/liz/sso; v=""; [[ -f "$d/version" ]] && v=$(<"$d/version"); a=$(systemctl is-active cas 2>/dev/null || echo "Unknown")
           p=$(grep -i '^server\.port=' "$d/config/application.properties" | awk -F= '{print $NF}' | tr -d ' ')
           echo "M|$(b64 sso)|$(b64 "$v")|$(b64 "$a")|$(b64 "$p")";;
      webop) d=/OnionSoftware/WebOP4.5; v=""; [[ -f "$d/version" ]] && v=$(<"$d/version"); a=$(systemctl is-active webop 2>/dev/null || echo "Unknown")
           echo "M|$(b64 webop)|$(b64 "$v")|$(b64 "$a")|$(b64 "")";;
      assetmanager) d=/usr/local/liz/assetmanager; v=""; [[ -f "$d/version" ]] && v=$(<"$d/version"); a=$(systemctl is-active assetmanager 2>/dev/null || echo "Unknown")
           echo "M|$(b64 assetmanager)|$(b64 "$v")|$(b64 "$a")|$(b64 "")";;
    esac
  fi
done
`

// machineID reads the collector's /etc/machine-id answer: the id, or why there
// is none (the patchmap upload is not written without it).
func machineID(v map[string]string) (id, why string) {
	switch v["machine_id_err"] {
	case "missing":
		return "", "서버에 /etc/machine-id 파일이 없습니다"
	case "unreadable":
		return "", "서버의 /etc/machine-id 를 읽을 수 없습니다"
	}
	if id = strings.TrimSpace(v["machine_id"]); id == "" {
		if _, ok := v["machine_id"]; ok {
			return "", "서버의 /etc/machine-id 가 비어 있습니다"
		}
		return "", "machine-id 를 읽지 못했습니다 (점검 결과에 값 없음)"
	}
	return id, ""
}

func presence(s string) string {
	if s == "" {
		return "missing"
	}
	return "found"
}

// OSCheckAccess is the pre-flight answer for one server: can the check run there.
type OSCheckAccess struct {
	HostID string `json:"hostId"`
	User   string `json:"user"`
	OK     bool   `json:"ok"`
	Root   bool   `json:"root"`
	Sudo   bool   `json:"sudo"`
	Msg    string `json:"msg,omitempty"`
}

// CheckOSCheckAccess logs in and tells whether the account is root or can sudo,
// so the view can warn before the check starts. Nothing runs on the server
// besides "id -u".
func (m *Manager) CheckOSCheckAccess(ctx context.Context, h host.Host, resolve HostResolver) OSCheckAccess {
	a := OSCheckAccess{HostID: h.ID, User: h.User}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	sh, err := m.OpenOneShot(ctx, h, resolve)
	if err != nil {
		a.Msg = "접속 실패: " + err.Error()
		return a
	}
	defer sh.Close()
	a.Root, a.Sudo = sh.Root, sh.Sudo
	a.OK = sh.Root || sh.Sudo
	if !a.OK {
		a.Msg = h.User + " 계정은 root 가 아니고 sudo 도 안 돼서 MariaDB·Redis·ClickHouse 접속 정보와 일부 설정을 읽을 수 없어요 — root 또는 sudo 가 되는 계정으로 점검하세요"
	}
	return a
}

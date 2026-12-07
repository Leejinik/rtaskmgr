package monitor

import (
	"regexp"
	"strings"
	"testing"

	"rtaskmgr/internal/oscheck"
)

func TestNativeCredentialParsers(t *testing.T) {
	lines := "\twhile [[ \"$(mysql -h server_vip -u root --password=S3cr?t -Nse \"select 1\")\" != 1 ]]; do\n" +
		"\t\tlocal W=`mysql -h server_vip -u root -pOther --execute=\"x\"`"
	if got := mysqlRootPassword(lines); got != "S3cr?t" {
		t.Errorf("mysql %q", got)
	}
	if got := mysqlRootPassword(`mysql -uroot -p'quoted pw' -e x`); got != "quoted pw" {
		t.Errorf("quoted %q", got)
	}
	if got := redisPassword("# requirepass foobared\nrequirepass \"abc\"\n"); got != "abc" {
		t.Errorf("redis %q", got)
	}
	users := `<?xml version="1.0"?><yandex><users><default>
<!-- Example: <password>qwerty</password> -->
<password>real-one</password><networks><ip>::/0</ip></networks></default>
<readonly><password>ro</password></readonly></users></yandex>` + "\x01" +
		`<yandex><users><default><password>override</password></default></users></yandex>` + "\x01"
	if got := clickhousePassword(users); got != "override" {
		t.Errorf("clickhouse %q", got)
	}
	if got := clickhousePassword(strings.Split(users, "\x01")[0]); got != "real-one" {
		t.Errorf("clickhouse (comment must be skipped) %q", got)
	}
}

// The collector's command line is visible in `ps` on the server: it must never
// carry a credential — they arrive on stdin only.
func TestNativeCollectScriptCarriesNoCredential(t *testing.T) {
	all := oscheck.RoleFlags{Known: true, OS: true, MariaDB: true, Galera: true, ClickHouse: true, Modules: true, Opensource: true, Keepalived: true, Sentinel: true}
	s := NativeCollectScript(all) + nativePrepScript
	for _, bad := range []string{"onion", "-p'", "--password ", "-a ", "requirepass "} {
		if strings.Contains(s, bad) && bad != "requirepass " {
			t.Errorf("collector contains %q", bad)
		}
	}
	if !strings.Contains(s, "IFS= read -r MYSQL_PWD") || !strings.Contains(s, "exec </dev/null") {
		t.Error("secrets must come from stdin, then stdin closed")
	}
	if !strings.Contains(s, "env -u REDISCLI_AUTH") {
		t.Error("sentinel calls must not send the data port's password")
	}
	writes := regexp.MustCompile("(^|[\\s;|&(`])(rm|mv|cp|chown|chmod|tee|touch|mkdir|kill|systemctl (start|stop|restart|reload|enable|disable))\\s|[^2&]> *(/[^d]|[a-zA-Z_$])|INSERT |UPDATE |DELETE |DROP |FLUSH|CONFIG SET")
	for _, line := range strings.Split(s, "\n") {
		if m := writes.FindString(line); m != "" {
			t.Errorf("collector is not read-only: %q in %q", m, line)
		}
	}
}

func TestParseNativeLines(t *testing.T) {
	r := parseNativeLines("noise\nV|a|aGk=\nN|ZXRoMA==|MTAwMA==|dXA=|\nM|bGl6YWRtaW4=|||\nV|bad|!!\n")
	if r.V["a"] != "hi" || len(r.NICs) != 1 || r.NICs[0].Speed != "1000" || len(r.Dirs) != 1 || r.Dirs[0].Name != "lizadmin" || r.V["bad"] != "" {
		t.Errorf("%+v", r)
	}
}

// /etc/machine-id identifies the server in the patchmap upload: the collector
// reads it (read-only) and a missing one gives a reason, never an empty id.
func TestNativeMachineID(t *testing.T) {
	s := NativeCollectScript(oscheck.RoleFlags{Known: true, OS: true})
	if !strings.Contains(s, "/etc/machine-id") || !strings.Contains(s, "now_rfc3339") {
		t.Fatal("collector must read /etc/machine-id and the server clock")
	}
	for _, tc := range []struct {
		v       map[string]string
		id, why string
	}{
		{map[string]string{"machine_id": "abc123"}, "abc123", ""},
		{map[string]string{"machine_id_err": "missing"}, "", "서버에 /etc/machine-id 파일이 없습니다"},
		{map[string]string{"machine_id_err": "unreadable"}, "", "서버의 /etc/machine-id 를 읽을 수 없습니다"},
		{map[string]string{"machine_id": ""}, "", "서버의 /etc/machine-id 가 비어 있습니다"},
		{map[string]string{}, "", "machine-id 를 읽지 못했습니다 (점검 결과에 값 없음)"},
	} {
		id, why := machineID(tc.v)
		if id != tc.id || why != tc.why {
			t.Errorf("%v → %q %q", tc.v, id, why)
		}
	}
}

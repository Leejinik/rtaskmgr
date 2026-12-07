package oscheck

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func richRaw(lizType string) NativeRaw {
	r := NativeRaw{LizType: lizType, V: map[string]string{
		"host_info": "server_1", "os_version": "Red Hat Enterprise Linux 8.6 (Ootpa)", "kernel_version": "4.18.0-372.9.1.el8.x86_64",
		"uptime_info": " 10:00:00 up 3 days", "cpu_info": "x", "mem_info": "x", "mem_swap_info": "x",
		"resolv_info": "nameserver 10.0.0.53\nsearch a & <b>", "ulimit_info": "65535", "hosts_file_info": "x", "hosts_info": "127.0.0.1 localhost",
		"df_th": "h\n/dev/a xfs 1G 1G 1G 48% /\n/dev/b xfs 1G 1G 1G 36% /data",
		"firewall_info": "x", "iptables_info": "x", "iptables_nat_info": "x", "route_info": "x", "ntp_info": "x",
		"ntp_connect_info": "x", "ntp_setting": "x", "fd_total_count": "3684", "fd_top20": "PID: 1 | NAME: <systemd> | fd count: 9",
		"keepalived_version": "Keepalived v2.1.5 (07/13,2020)", "keepalived_status": "inactive",
		"keepalived_time": "+ x\nreal\t0m0.055s\nuser\t0m0.008s\nsys\t0m0.008s", "keepalived_message_file_brith": "2026-11-15",
		"keepalived_restart_count": "0", "keepalived_setting": "x", "keepalived_find_file": "x",
		"kafka_version": "2.7.0 ", "kafka_status": "active", "kafka_brokers_info": "[1, 2, 3]", "kafka_topic": "a",
		"kafka_checkvalue_role": "Topic: liz.checkvalue.topic\n\tTopic: liz.checkvalue.topic\tPartition: 0\tLeader: 3\tReplicas: 3,2,1\tIsr: 3,2,1",
		"kafka_retention_config": "72", "kafka_consumer_leader": "\nGROUP TOPIC PARTITION C L LAG\ng t 0 1 1 0", "kafka_consumer": "x",
		"mariadb_version": "10.5.18-MariaDB", "mariadb_status": "active", "mariadb_role": "Synced", "mariadb_acl": "x",
		"mariadb_timeout": "x", "mariadb_max_connection": "max_connections\t10000", "mariadb_process_list": "29",
		"mariadb_sleep_list": "", "mariadb_dir_check": "x", "mariadb_wsrep_status": "wsrep_incoming_addresses\tdb_2:0,,db_1:0",
		"connect_string_list": "liz.db.connect.string\tjdbc:x?a=1&b=</td>", "active_device_check": "3", "active_checkpoint_check": "4",
		"checkpoint_time_to_live_count": "2", "checkpoint_time_to_live_list": "p1,\np2,", "device_type": "90",
		"clickhouse_status": "active", "clickhouse_version": "ClickHouse server version 21.9.2.17 (official build).",
		"clickhouse_engine_rows": "liz\tcheckvalue\tReplicatedMergeTree", "clickhouse_max_threads": "max_threads\t\\'auto(16)\\'",
		"redis_version": "redis-cli 6.2.16", "redis_status": "active", "redis_port_check": "x", "redis_role": "role:slave\r", "redis_info": "x",
		"redis_sentinel_version": "6.2.16", "redis_sentinel_status": "active", "redis_sentinel_port_check": "x",
		"redis_sentinel_role": "master0:name=mymaster,status=ok,address=server_2:5000,slaves=2,sentinels=3", "redis_sentinel_info": "x",
		"hostname": "server_1", "today_iso": "2026-11-16", "now_time": "10:20:30",
	}, NICs: []NativeNIC{{Name: "ens33", Speed: "1000", Link: "up"}, {Name: "cni0", Speed: "-1", Link: "down", IPv6Line: "IP6.ADDRESS[1]: fe80::1/64"}},
		Dirs: []NativeModuleDir{{Name: "lizadmin", Version: "LizAdmin v10.2.7", Active: "active", Port: "443"}, {Name: "liz-lizlogbackup", Active: "inactive\nUnknown"}}}
	return r
}

func nativeReport(lizType, lang string) *Report {
	raw := richRaw(lizType)
	items, mods := NativeItems(raw, lang)
	r := NewReport(raw.V["hostname"], RoleName(lizType), raw.V["today_iso"], items, mods)
	r.StartTime, r.Lang, r.Details = raw.V["now_time"], lang, NativeDetails(raw)
	return r
}

// The export must read back through Parse into the same rows: same canonical
// key, status, unmasked value and note, the same header and module list.
func TestRenderHTMLRoundTrip(t *testing.T) {
	for _, tc := range []struct{ typ, lang string }{{"1", "ko"}, {"1", "en"}, {"5", "ja"}, {"6", "ko"}} {
		r := nativeReport(tc.typ, tc.lang)
		back, err := Parse(RenderHTML(r))
		if err != nil {
			t.Fatal(err)
		}
		if len(back.Warnings) != 0 {
			t.Errorf("%v: format warnings %v", tc, back.Warnings)
		}
		if back.Host != r.Host || back.Role != r.Role || back.Date != r.Date || back.StartTime != r.StartTime {
			t.Errorf("%v: header %q %q %q %q", tc, back.Host, back.Role, back.Date, back.StartTime)
		}
		if len(back.Items) != len(r.Items) {
			t.Fatalf("%v: %d rows back, %d written", tc, len(back.Items), len(r.Items))
		}
		for _, it := range r.Items {
			b, ok := back.Item(it.Key)
			if !ok {
				t.Errorf("%v: %s lost", tc, it.Key)
				continue
			}
			if b.RawKey != "" || b.Status != it.Status || b.RawResult() != it.RawResult() || b.Note != it.Note || b.Result != it.Result {
				t.Errorf("%v: %s\n wrote %s %q %q\n read  %s %q %q", tc, it.Key, it.Status, it.RawResult(), it.Note, b.Status, b.RawResult(), b.Note)
			}
		}
		if !reflect.DeepEqual(back.Modules, r.Modules) {
			t.Errorf("%v: modules\n%+v\n%+v", tc, r.Modules, back.Modules)
		}
		if d := CompareWith(back, r, CompareOptions{}); d.Mismatch != 0 || d.Intended != 0 {
			t.Errorf("%v: compare %+v", tc, d)
		}
	}
}

func TestRenderHTMLEscapesEverything(t *testing.T) {
	h := string(RenderHTML(nativeReport("1", "ko")))
	for _, raw := range []string{"&b=</td>", "<b>", "<systemd>"} {
		if strings.Contains(h, raw) {
			t.Errorf("unescaped %q in the HTML", raw)
		}
	}
	for _, want := range []string{"&lt;b&gt;", ".status-ok    { color: #0B5EAA; }", "<h2>Redis-Sentinel Maintenance Result</h2>",
		"<td>1-22_firewall_info</td>", "toggleSection('os-check-list')", "Liz Module logs print"} {
		if !strings.Contains(h, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Index(h, "<td>1-2_OS_Version</td>") > strings.Index(h, "<td>1-10_hosts_file</td>") {
		t.Error("rows must follow sort -V order (1-2 before 1-10)")
	}
}

// A report of a real server parses, renders and parses again to the same rows.
func TestRenderHTMLFromRealReport(t *testing.T) {
	p := filepath.Join("testdata", "private", "logan_server_1.html")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Skip("비공개 표본 없음")
	}
	a, _ := Parse(b)
	c, err := Parse(RenderHTML(a))
	if err != nil {
		t.Fatal(err)
	}
	// The export writes canonical keys, so the script's misnumbered/misspelt keys
	// (1-13_firewall_info, 1-14_iptables_info, 5-7_MariDB_…) differ in spelling only.
	for _, r := range CompareWith(a, c, CompareOptions{}).Rows {
		if r.Class != DiffSame && r.What != "key" {
			t.Errorf("%+v", r)
		}
	}
}

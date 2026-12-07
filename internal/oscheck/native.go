package oscheck

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Built-in check: rows produced by rtaskmgr itself from values collected on the
// server (internal/monitor/oscheck_native.go). Each row reproduces what
// mk119_service_check.sh (2026-04-01) prints, so the script can serve as the
// answer sheet while the standard moves here — except the script's known bugs,
// which are fixed and marked with Item.Corrected / CorrectedFields so a
// comparison reports them as intended differences, not mismatches.

// RoleFlags is the script's per-role switchboard (the liz_type case statement).
type RoleFlags struct {
	Known      bool
	OS         bool
	MariaDB    bool // MariaDB rows and the Liz (2-x) rows
	Galera     bool
	ClickHouse bool
	Modules    bool
	Opensource bool // Keepalived/Kafka/Galera/MariaDB/ClickHouse/Redis blocks run at all
	Keepalived bool
	Sentinel   bool
}

var roleTable = map[string]struct {
	name string
	f    RoleFlags
}{
	"1":  {"Primary Server with Log Database #1", RoleFlags{true, true, true, false, true, true, true, true, true}},
	"2":  {"Secondary Server with Log Database #2", RoleFlags{true, true, true, false, true, true, true, true, true}},
	"3":  {"Primary Server", RoleFlags{true, true, true, false, false, true, true, true, false}},
	"4":  {"Secondary Server", RoleFlags{true, true, true, false, false, true, true, true, false}},
	"5":  {"Coordinator Server", RoleFlags{true, true, false, true, false, true, true, false, true}},
	"6":  {"Log Database #1", RoleFlags{true, true, false, false, true, true, true, true, false}},
	"7":  {"Log Database #2", RoleFlags{true, true, false, false, true, true, true, true, false}},
	"10": {"Single Liz Server", RoleFlags{true, true, true, false, true, true, true, false, false}},
	"11": {"Third Server with Log Database #3", RoleFlags{true, true, true, false, true, true, true, true, true}},
}

// RoleFlagsFor maps the last field of /usr/local/liz/liztype.conf. Types 8 and 9
// ("미 구현 타입") and unknown types run nothing, as in the script.
func RoleFlagsFor(lizType string) RoleFlags {
	return roleTable[strings.TrimSpace(lizType)].f
}

// RoleName is the role printed in the report header.
func RoleName(lizType string) string {
	t := strings.TrimSpace(lizType)
	if r, ok := roleTable[t]; ok {
		return r.name
	}
	if t == "8" || t == "9" {
		return ""
	}
	return "알 수 없는 Liz Type, 점검이 필요합니다."
}

// NativeRaw is what the collector brought back.
type NativeRaw struct {
	LizType string
	V       map[string]string // variable name → value as a shell $(...) holds it
	NICs    []NativeNIC
	Dirs    []NativeModuleDir
}

// NativeNIC is one /sys/class/net entry (lo-like names excluded, as in the script).
type NativeNIC struct{ Name, Speed, Link, IPv6Line string }

// NativeModuleDir is one /usr/local/liz/liz* directory or external service.
type NativeModuleDir struct{ Name, Version, Active, Port string }

// Corrections. Each names what was wrong in the script; the fields it changes are
// in Item.CorrectedFields.
const (
	CorrStatusDown   = "서비스 상태 행: sh 는 active 가 아닌 값(inactive·failed·포트 없음)도 파랑(정상)으로 칠함 → 빨강(fail)"
	CorrSkipKey      = "sh 생략 목록의 키 오타 6-6_ClikckHouse_cluster_size → 표준 키"
	CorrDiskExceeds  = "디스크 80% 초과 문구가 영어(exceeds)라 sh 의 「초과」 판정에 안 걸려 파랑 → 경고(warn)"
	CorrNICIssue     = "NIC 이상(속도 낮음·link down)인데 sh 는 파랑 → 경고(warn)"
	CorrIPv6Join     = "IPv6 상태를 NIC 사이 구분 없이 이어 붙임 → NIC 마다 한 줄"
	CorrBirthTypo    = "3-4 값의 오타 Brith → Birth"
	CorrMaxConn      = "max_connections 가 10000 이 아니면 「문제:」라고 쓰면서 파랑 → 경고(warn)"
	CorrSleepInverse = "5-8 판정이 거꾸로(긴 쿼리가 있으면 「Sleep Process is null」, 없으면 빈 값) → 없으면 「Sleep Process is null」, 있으면 목록·경고"
	CorrKeyDup       = "번호 중복 키(1-13·1-14·2-5 가 두 행씩) → 같은 절 끝 번호로 옮김"
	CorrKeyTypo      = "키 오타 5-7_MariDB_Process_List → 5-7_MariaDB_Process_List"
	CorrSkipMissing  = "MariaDB 를 안 보는 역할에서 5-9·5-10 행이 아예 빠짐 → 「Check not required」로 냄"
	CorrSentinelNote = "Sentinel 생략 분기가 설명을 CHECK_DESC(쓰이지 않는 변수)에 넣어 설명 칸이 빔 → 설명 채움"
	CorrNoteMissing  = "4-9·4-10 설명이 한국어만 있어 en/ja 보고서에서 빈 칸 → 번역 추가"
)

var renamed = map[string]string{ // canonical (new) key → the script's key
	"1-22_firewall_info":                     "1-13_firewall_info",
	"1-23_iptables_info":                     "1-14_iptables_info",
	"2-25_Liz_Checkpoint_Time_To_Live_List":  "2-5_Liz_Checkpoint_Time_To_Live_List",
	"5-7_MariaDB_Process_List":               "5-7_MariDB_Process_List",
}

var extraNotes = map[string]map[string]string{
	"4-9_KAFKA_Consumer_LAG":    {"en": "Check the LAG of the KAFKA consumer liz loader.", "ja": "KAFKA Consumer liz loader の LAG を確認します。"},
	"4-10_KAFKA_Consumer_Group": {"en": "Check all KAFKA consumer groups.", "ja": "KAFKA Consumer の全グループを確認します。"},
}

var sentinelSkipNote = map[string]string{
	"ko": "Redis Sentinel 을 쓰지 않는 역할에서는 제외됩니다.",
	"en": "Excluded on roles without Redis Sentinel.",
	"ja": "Redis Sentinel を使わない役割では除外されます。",
}

// variantNotes are the rows whose Note depends on the value (the script assigns
// it inside if/else); scriptNotes holds only the last assignment.
var variantNotes = map[string]map[string]map[string]string{
	"1-12_disk_info": {
		"exceeds": {"ko": "DISK의 사용량, 타입을 확인합니다. (디스크를 점검해주세요.)", "en": "Check the disk usage and type. (Please inspect the disk.)", "ja": "ディスクの使用量とタイプを確認します。（ディスクを点検してください。）"},
	},
	"4-3_KAFKA_Brokers": {
		"single":   {"ko": "(Single 환경) KAFKA brokers가 [1]입니다.", "en": "(Single environment) KAFKA brokers is [1].", "ja": "(Single環境)KAFKAのBrokersは[1]です。"},
		"standard": {"ko": "(Standard 환경) KAFKA brokers가 [1, 2, 3]입니다.", "en": "(Standard environment) KAFKA brokers are [1, 2, 3].", "ja": "(Standard環境)KAFKAのBrokersは[1, 2, 3]です。"},
		"other":    {"ko": "KAFKA Brokers 값이 %s 입니다. 올바른 값은 [1] 또는 [1, 2, 3]이어야 합니다.", "en": "The value of KAFKA Brokers is %s. The correct value should be [1] or [1, 2, 3].", "ja": "KAFKAのBrokersの値は %s です。正しい値は [1] または [1, 2, 3] である必要があります。"},
		"failed":   {"ko": "KAFKA brokers의 값을 조회합니다.", "en": "Check the value of KAFKA brokers.", "ja": "KAFKAのBrokersの値を確認します。"},
	},
}

var criticalKernels = []string{"4.18.0-372.91.1.el8_6.x86_64", "4.18.0.477.10.1.el8_8.x86_64"}

// NativeItems builds every row and the module list.
func NativeItems(raw NativeRaw, lang string) ([]Item, []Module) {
	f := RoleFlagsFor(raw.LizType)
	v := func(k string) string { return raw.V[k] }
	var out []Item
	note := func(key, branch string) string {
		src := key
		if old, ok := renamed[key]; ok {
			src = old
		}
		n := scriptNotes[src][branch][lang]
		if n == "" {
			if spec, _ := Lookup(key); spec != nil {
				for _, a := range spec.Aliases {
					if n = scriptNotes[a][branch][lang]; n != "" {
						break
					}
				}
			}
		}
		return n
	}
	add := func(key, value, branch string) *Item {
		it := NewItem(key, value, note(key, branch))
		if _, ok := renamed[key]; ok {
			it.correct(CorrKeyRenameReason(key), "key")
		}
		out = append(out, it)
		return &out[len(out)-1]
	}
	orVF := func(s string) string { return orElse(s, "Verification failed") }
	checked := func(s string) string {
		if s == "" {
			return "Verification failed"
		}
		return "Checked"
	}
	notFailed := func(s, ok, bad string) string { // [[ "$s" != *"failed"* ]] && echo ok || echo bad
		if strings.Contains(s, "failed") {
			return bad
		}
		return ok
	}
	statusRow := func(it *Item, good func(string) bool) {
		if it.Status != StatusFail && !good(it.RawResult()) {
			it.Status = StatusFail
			it.correct(CorrStatusDown, "status")
		}
	}
	isActive := func(s string) bool { return s == "active" }

	if f.OS {
		add("1-1_Hostname", notFailed(v("host_info"), v("host_info"), "FAIL"), "run")
		add("1-2_OS_Version", notFailed(v("os_version"), v("os_version"), "FAIL"), "run")
		k := v("kernel_version")
		kr := k
		for _, c := range criticalKernels {
			if k == c {
				kr = "주의 (커널 문제를 확인해주세요.)<br> " + k
			}
		}
		add("1-3_Kernel_Version", kr, "run")
		add("1-4_Uptime", notFailed(v("uptime_info"), v("uptime_info"), "FAIL"), "run")
		add("1-5_CPU_info", notFailed(v("cpu_info"), "Checked", v("cpu_info")), "run")
		add("1-6_memory_info", notFailed(v("mem_info"), "Checked", v("mem_info")), "run")
		add("1-7_swap_memory_info", notFailed(v("mem_swap_info"), "Checked", "FAIL"), "run")
		add("1-8_resolv", orElse(v("resolv_info"), "None"), "run")
		add("1-9_ulimit_info", notFailed(v("ulimit_info"), v("ulimit_info"), "FAIL"), "run")
		add("1-10_hosts_file", notFailed(v("hosts_file_info"), "Checked", "FAIL"), "run")
		add("1-11_hosts", notFailed(v("hosts_info"), "Checked", "FAIL"), "run")
		problem, list := dfRows(v("df_th"))
		if problem != "" {
			it := add("1-12_disk_info", "Filesystem usage exceeds 80%: "+problem, "run")
			it.Note = Text(variantNotes["1-12_disk_info"]["exceeds"][lang])
			if it.Status == StatusOK {
				it.Status = StatusWarn
				it.correct(CorrDiskExceeds, "status")
			}
		} else {
			add("1-12_disk_info", list, "run")
		}
		nicVal, issues, ipv6Raw, ipv6Fixed := nicRows(raw.NICs)
		it := add("1-13_NIC_status", nicVal, "run")
		if issues && it.Status == StatusOK {
			it.Status = StatusWarn
			it.correct(CorrNICIssue, "status")
		}
		if ipv6Raw == "" {
			ipv6Raw, ipv6Fixed = "No information available.", "No information available."
		}
		it = add("1-14_IPV6_status", ipv6Fixed, "run")
		if ipv6Fixed != ipv6Raw {
			it.correct(CorrIPv6Join, "result")
		}
		add("1-22_firewall_info", notFailed(v("firewall_info"), "Checked", "FAIL"), "run")
		add("1-23_iptables_info", notFailed(v("iptables_info"), "Checked", "FAIL"), "run")
		add("1-15_iptables_nat_info", notFailed(v("iptables_nat_info"), "Checked", "FAIL"), "run")
		add("1-16_route_info", notFailed(v("route_info"), "Checked", "FAIL"), "run")
		add("1-17_ntp_info", notFailed(v("ntp_info"), "Checked", "FAIL"), "run")
		add("1-18_ntp_connect_info", notFailed(v("ntp_connect_info"), "Checked", "FAIL"), "run")
		add("1-19_ntp_setting", notFailed(v("ntp_setting"), "Checked", "FAIL"), "run")
		add("1-20_message_log", "Checked", "run") // the script never judges the log; kept as is (see README)
		add("1-21_fdlist", notFailed(v("fd_top20"), v("fd_total_count"), "FAIL"), "run")
	}

	if f.Opensource {
		if f.Keepalived {
			add("3-1_Keepalived_version", orVF(v("keepalived_version")), "run")
			statusRow(add("3-2_Keepalived_status", orVF(v("keepalived_status")), "run"), isActive)
			kt := v("keepalived_time")
			if kt == "" {
				add("3-3_Keepalived_run_time", "Verification failed", "run")
			} else {
				ls := strings.Split(kt, "\n")
				if len(ls) > 3 {
					ls = ls[len(ls)-3:]
				}
				for i := range ls {
					ls[i] += "<br>"
				}
				add("3-3_Keepalived_run_time", strings.Join(ls, "\n"), "run")
			}
			if c := v("keepalived_restart_count"); c != "" {
				it := add("3-4_Keepalived_restart_count", "Birth: "+v("keepalived_message_file_brith")+"<br>\nRestart count: "+c, "run")
				it.correct(CorrBirthTypo, "result")
			} else {
				add("3-4_Keepalived_restart_count", "조회 실패", "run")
			}
			add("3-5_Keepalived_setting", checked(v("keepalived_setting")), "run")
			add("3-6_Keepalived_find_file", checked(v("keepalived_find_file")), "run")
		} else {
			for _, k := range []string{"3-1_Keepalived_version", "3-2_Keepalived_status", "3-3_Keepalived_run_time", "3-4_Keepalived_restart_count", "3-5_Keepalived_setting", "3-6_Keepalived_find_file"} {
				add(k, "Check not required", "skip")
			}
		}

		// Kafka (every role)
		add("4-1_KAFKA_version", orVF(v("kafka_version")), "run")
		statusRow(add("4-2_KAFKA_status", orVF(v("kafka_status")), "run"), isActive)
		bi := v("kafka_brokers_info")
		it43 := add("4-3_KAFKA_Brokers", orVF(bi), "run")
		switch {
		case bi == "":
			it43.Note = Text(variantNotes["4-3_KAFKA_Brokers"]["failed"][lang])
		case bi == "[1]":
			it43.Note = Text(variantNotes["4-3_KAFKA_Brokers"]["single"][lang])
		case bi == "[1, 2, 3]":
			it43.Note = Text(variantNotes["4-3_KAFKA_Brokers"]["standard"][lang])
		default:
			it43.Note = Text(strings.Replace(variantNotes["4-3_KAFKA_Brokers"]["other"][lang], "%s", bi, 1))
		}
		add("4-4_KAFKA_topic", checked(v("kafka_topic")), "run")
		role := v("kafka_checkvalue_role")
		if role == "" {
			add("4-5_KAFKA_Leader", "Verification failed", "run")
			add("4-6_KAFKA_Follower", "Verification failed", "run")
		} else {
			last := lastLine(role)
			add("4-5_KAFKA_Leader", "server_"+field(last, 6), "run")
			f8 := strings.Split(field(last, 8), ",")
			pick := func(i int) string {
				if i < len(f8) {
					return f8[i]
				}
				return ""
			}
			var parts []string
			for _, r := range strings.Fields(pick(1) + " " + pick(2)) {
				parts = append(parts, "server_"+r)
			}
			add("4-6_KAFKA_Follower", strings.Join(parts, ", "), "run")
		}
		ret := v("kafka_retention_config")
		if ret != "" {
			add("4-7_KAFKA_Retention_Config", ret+" Hour", "run")
		} else {
			add("4-7_KAFKA_Retention_Config", "Verification failed", "run")
		}
		if tr := retentionMS(v("kafka_topic_line")); tr != "" {
			add("4-8_KAFKA_Retention_Topic", tr+" ms", "run")
		} else if ret != "" {
			n, _ := strconv.ParseInt(ret, 10, 64)
			add("4-8_KAFKA_Retention_Topic", strconv.FormatInt(n*3600000, 10)+" ms (fallback)", "run")
		} else {
			add("4-8_KAFKA_Retention_Topic", "Verification failed", "run")
		}
		cl := v("kafka_consumer_leader")
		if cl == "" {
			noteFix(add("4-9_KAFKA_Consumer_LAG", "Verification failed", "run"), lang)
		} else {
			noteFix(add("4-9_KAFKA_Consumer_LAG", consumerLag(cl), "run"), lang)
		}
		noteFix(add("4-10_KAFKA_Consumer_Group", checked(v("kafka_consumer")), "run"), lang)

		if f.Galera {
			statusRow(add("5-16_Galera_status", orVF(v("galera_status")), "run"), isActive)
			add("5-17_Galera_Cluster", checked(v("galera_info")), "run")
			add("5-18_Galera_Port_Listening", orElse(mapNonEmpty(v("galera_listen_port"), "Checked"), "No listen Port available"), "run")
		} else {
			for _, k := range []string{"5-16_Galera_status", "5-17_Galera_Cluster", "5-18_Galera_Port_Listening"} {
				add(k, "Check not required", "skip")
			}
		}

		if f.MariaDB {
			add("5-1_MariaDB_version", orVF(v("mariadb_version")), "run")
			statusRow(add("5-2_MariaDB_status", orVF(v("mariadb_status")), "run"), isActive)
			add("5-3_MariaDB_Role", orVF(v("mariadb_role")), "run")
			add("5-4_MariaDB_ACL_info", checked(v("mariadb_acl")), "run")
			add("5-5_MariaDB_Session_Info", checked(v("mariadb_timeout")), "run")
			mc := awkCol(v("mariadb_max_connection"), 2)
			switch {
			case mc == "":
				add("5-6_MariaDB_Max_Session_Count", "Verification failed", "run")
			case bashInt(mc) == 10000 && isInt(mc):
				add("5-6_MariaDB_Max_Session_Count", mc, "run")
			default:
				it := add("5-6_MariaDB_Max_Session_Count", "문제: max_connections is "+mc+" (expected 10000)", "run")
				if it.Status == StatusOK {
					it.Status = StatusWarn
					it.correct(CorrMaxConn, "status")
				}
			}
			add("5-7_MariaDB_Process_List", orVF(v("mariadb_process_list")), "run")
			if sl := v("mariadb_sleep_list"); sl == "" {
				it := add("5-8_MariaDB_Sleep_Process", "Sleep Process is null", "run")
				it.correct(CorrSleepInverse, "result")
			} else {
				it := add("5-8_MariaDB_Sleep_Process", sl, "run")
				it.Status = StatusWarn
				it.correct(CorrSleepInverse, "result", "status")
			}
			add("5-9_MariaDB_DIR_List", checked(v("mariadb_dir_check")), "run")
			if ws := v("mariadb_wsrep_status"); ws != "" {
				add("5-10_MariaDB_Incoming_Addresses", awkCol(ws, 2), "run")
			} else {
				add("5-10_MariaDB_Incoming_Addresses", "Verification failed", "run")
			}

			add("2-1_Liz_Connect_Strings", checked(v("connect_string_list")), "run")
			add("2-2_Liz_Device", checked(v("active_device_check")), "run")
			add("2-3_Liz_Checkpoint", checked(v("active_checkpoint_check")), "run")
			add("2-4_alarm_policy_enable_action_check", orElse(mapNonEmpty(v("alarm_policy_enable_action_check"), "Checked"), "NONE"), "run")
			if c := v("checkpoint_time_to_live_count"); c != "" {
				add("2-5_Liz_Checkpoint_Time_To_Live_Count", c, "run")
				if isInt(c) && bashInt(c) > 0 {
					ls := strings.Split(v("checkpoint_time_to_live_list"), "\n")
					for i := range ls {
						ls[i] = strings.TrimSuffix(ls[i], ",")
					}
					add("2-25_Liz_Checkpoint_Time_To_Live_List", strings.Join(ls, "\n"), "run")
				}
			} else {
				add("2-5_Liz_Checkpoint_Time_To_Live_Count", "Verification failed", "run")
			}
			add("2-6_Liz_Interface_Type", checked(v("device_interface_type")), "run")
			add("2-7_Liz_Device_type_Count", orVF(v("device_type")), "run")
			add("2-8_Liz_Support_Device_Driver_Count", orVF(v("support_device_driver")), "run")
			add("2-9_Liz_Alarm_Count", orVF(v("alarm_count")), "run")
			add("2-10_Liz_Check_Interval", checked(v("interval_checkpoint")), "run")
			add("2-11_Liz_Logging_Interval", checked(v("logging_interval_checkpoint")), "run")
			for i, s := range []string{"normal", "warning", "minor", "critical", "fatal"} {
				add("2-"+strconv.Itoa(12+i)+"_"+s+"_event_alarm", orVF(v(s+"_event_alarm")), "run")
			}
			for i, s := range []string{"SMS", "EMAIL", "KATOK", "SLACK"} {
				add("2-"+strconv.Itoa(17+i)+"_"+strings.ToLower(s)+"_alarm_count", checked(v("count_"+s)), "run")
			}
			add("2-21_device_control_count", orVF(v("device_control_count")), "run")
			add("2-22_Meta_data_Information", checked(v("mariadb_meta_data_information")), "run")
			add("2-23_API_Cache_Specify_Rule_Check", orVF(v("mariadb_api_enable_cache_specify_rule")), "run")
			add("2-24_Liz_Module_Failover_Check", orVF(v("mariadb_failover_count")), "run")
		} else {
			for _, k := range []string{"5-1_MariaDB_version", "5-2_MariaDB_status", "5-3_MariaDB_Role", "5-4_MariaDB_ACL_info", "5-5_MariaDB_Session_Info", "5-6_MariaDB_Max_Session_Count", "5-7_MariaDB_Process_List", "5-8_MariaDB_Sleep_Process"} {
				add(k, "Check not required", "skip")
			}
			for _, k := range []string{"5-9_MariaDB_DIR_List", "5-10_MariaDB_Incoming_Addresses"} {
				add(k, "Check not required", "skip").correct(CorrSkipMissing, "presence")
			}
			for _, s := range catalog {
				if s.ID[:2] == "2-" && s.Key != "2-25_Liz_Checkpoint_Time_To_Live_List" {
					add(s.Key, "Check not required", "skip")
				}
			}
		}

		if f.ClickHouse {
			statusRow(add("6-1_ClickHouse_status", orVF(v("clickhouse_status")), "run"), isActive)
			add("6-2_ClickHouse_version", orVF(v("clickhouse_version")), "run")
			add("6-3_ClickHouse_engine", orVF(awkCol(v("clickhouse_engine_rows"), 3)), "run")
			add("6-4_ClickHouse_max_thread", orVF(v("clickhouse_max_threads")), "run")
			add("6-5_ClickHouse_cpu_limit", orVF(v("clickhouse_cpu_limit")), "run")
			add("6-6_ClickHouse_cluster_size", orVF(v("clickhouse_cluster_size")), "run")
			add("6-7_ClickHouse_db_list", orVF(v("clickhouse_db_list")), "run")
			add("6-8_ClickHouse_table_list", orVF(v("clickhouse_table_list")), "run")
			add("6-9_ClickHouse_Daily_Data_Size", checked(v("clickhouse_daily_data_size")), "run")
			add("6-10_ClickHouse_Total_Data_Size", checked(v("row_total_data_size")), "run")
			add("6-11_ClickHouse_Today_Total_Count", checked(v("clickhouse_today_checkpoint_count")), "run")
			add("6-12_ClickHouse_Monthly_Total_Count", checked(v("clickhouse_monthly_checkpoint_count")), "run")
			add("6-13_ClickHouse_Daily_Avg_Count", checked(v("clickhouse_month_checkpoint_count")), "run")
			add("6-14_Clickhouse_DIR_size_check", checked(v("clickhouse_dir_size_check")), "run")
		} else {
			for _, s := range catalog {
				if s.ID[:2] == "6-" {
					it := add(s.Key, "Check not required", "skip")
					if s.Key == "6-6_ClickHouse_cluster_size" {
						it.correct(CorrSkipKey, "key")
					}
				}
			}
		}

		// Redis (every role)
		add("7-1_Redis_Version", orVF(v("redis_version")), "run")
		portRow := func(key, status, portCheck, port string) {
			val := status
			if status == "active" {
				if portCheck != "" {
					val = "active (port " + port + ")"
				} else {
					val = "active, but port " + port + " not found"
				}
			}
			statusRow(add(key, val, "run"), func(s string) bool { return s == "active (port "+port+")" })
		}
		portRow("7-2_Redis_status", v("redis_status"), v("redis_port_check"), "5000")
		add("7-3_Redis_Role", orVF(v("redis_role")), "run")
		add("7-4_Redis_Info", checked(v("redis_info")), "run")
		if f.Sentinel {
			add("8-1_Redis_Sentinel_Version", orVF(v("redis_sentinel_version")), "run")
			portRow("8-2_Redis_Sentinel_status", v("redis_sentinel_status"), v("redis_sentinel_port_check"), "26379")
			add("8-3_Redis_Sentinel_Role", orVF(v("redis_sentinel_role")), "run")
			add("8-4_Redis_Sentinel_Info", checked(v("redis_sentinel_info")), "run")
		} else {
			for _, k := range []string{"8-1_Redis_Sentinel_Version", "8-2_Redis_Sentinel_status", "8-3_Redis_Sentinel_Role", "8-4_Redis_Sentinel_Info"} {
				it := add(k, "Check not required", "skip")
				it.Note = sentinelSkipNote[lang]
				if it.Note == "" {
					it.Note = sentinelSkipNote["ko"]
				}
				it.correct(CorrSentinelNote, "note")
			}
		}
	}

	applyEnvironment(out, raw)
	applyReasons(out, raw)

	var mods []Module
	if f.Modules {
		mods = nativeModules(raw.Dirs)
	}
	if out == nil {
		out = []Item{}
	}
	if mods == nil {
		mods = []Module{}
	}
	return out, mods
}

// CorrKeyRenameReason explains a renamed key.
func CorrKeyRenameReason(key string) string {
	if key == "5-7_MariaDB_Process_List" {
		return CorrKeyTypo
	}
	return CorrKeyDup
}

func noteFix(it *Item, lang string) {
	if it.Note == "" && lang != "ko" {
		it.Note = extraNotes[it.Key][lang]
		it.correct(CorrNoteMissing, "note")
	}
}

func (it *Item) correct(reason string, fields ...string) {
	if it.Corrected == "" {
		it.Corrected = reason
	} else if !strings.Contains(it.Corrected, reason) {
		it.Corrected += " / " + reason
	}
	for _, f := range fields {
		found := false
		for _, g := range it.CorrectedFields {
			found = found || g == f
		}
		if !found {
			it.CorrectedFields = append(it.CorrectedFields, f)
		}
	}
}

func orElse(s, alt string) string {
	if s == "" {
		return alt
	}
	return s
}

func mapNonEmpty(s, to string) string {
	if s == "" {
		return ""
	}
	return to
}

func lastLine(s string) string {
	ls := strings.Split(s, "\n")
	return ls[len(ls)-1]
}

// field is awk's $n of one line ("" when missing).
func field(line string, n int) string {
	f := strings.Fields(line)
	if n-1 < len(f) {
		return f[n-1]
	}
	return ""
}

// awkCol is `echo "$s" | awk '{ print $n }'` with the trailing newline dropped.
func awkCol(s string, n int) string {
	if s == "" {
		return ""
	}
	ls := strings.Split(s, "\n")
	for i, l := range ls {
		ls[i] = field(l, n)
	}
	return strings.TrimRight(strings.Join(ls, "\n"), "\n")
}

var retentionSep = regexp.MustCompile(`retention.ms=`) // awk -F takes a regex: "." is any character

func retentionMS(line string) string {
	parts := retentionSep.Split(line, -1)
	if len(parts) < 2 {
		return ""
	}
	return strings.ReplaceAll(parts[1], " ", "")
}

// consumerLag is `echo "$x" | tail -n +2 | awk '{ print $6 }' | paste -sd ": " -`.
func consumerLag(x string) string {
	ls := strings.Split(x, "\n")
	if len(ls) < 2 {
		return ""
	}
	var b strings.Builder
	delims := []string{":", " "}
	for i, l := range ls[1:] {
		if i > 0 {
			b.WriteString(delims[(i-1)%2])
		}
		b.WriteString(field(l, 6))
	}
	return strings.TrimRight(b.String(), "\n")
}

func isInt(s string) bool {
	_, err := strconv.Atoi(strings.TrimSpace(s))
	return err == nil
}

// bashInt is how [[ x -gt n ]] reads x: a number, or 0.
func bashInt(s string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(s))
	return n
}

// dfRows reproduces the two awk passes over `df -Th` for /, /data and /home.
func dfRows(df string) (problem, list string) {
	var p, l []string
	for i, line := range strings.Split(df, "\n") {
		if i == 0 {
			continue
		}
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		mount := f[len(f)-1]
		if mount != "/" && mount != "/data" && mount != "/home" {
			continue
		}
		use := ""
		if len(f) >= 6 {
			use = f[5]
		}
		u := 0.0
		if len(use) > 0 {
			u = awkNum(use[:len(use)-1])
		}
		if u >= 80 {
			p = append(p, mount+" - "+strconv.FormatFloat(u, 'g', 6, 64)+"%")
		}
		l = append(l, mount+" - "+use+"<br>")
	}
	return strings.Join(p, "\n"), strings.Join(l, "\n")
}

var numPrefix = regexp.MustCompile(`^\s*[-+]?\d*\.?\d+`)

func awkNum(s string) float64 {
	n, _ := strconv.ParseFloat(strings.TrimSpace(numPrefix.FindString(s)), 64)
	return n
}

// nicRows reproduces network_info. ipv6Raw is the script's run-together text,
// ipv6Fixed one NIC per line.
func nicRows(nics []NativeNIC) (val string, issues bool, ipv6Raw, ipv6Fixed string) {
	var iss strings.Builder
	var v6 []string
	for _, n := range nics {
		sp, link := n.Speed, n.Link
		if sp != "unknown" && bashInt(sp) < 1000 {
			iss.WriteString("<li>NIC: " + n.Name + " speed is low at " + sp + " Mbps.</li>")
		}
		if link != "up" {
			iss.WriteString("<li>NIC: " + n.Name + " status is abnormal (" + link + ").</li>")
		}
		if link != "up" && bashInt(sp) == -1 {
			iss.WriteString("<li>NIC: Power is off for " + n.Name + ". Please check its status.</li>")
		}
		if n.IPv6Line != "" {
			v6 = append(v6, n.Name+": Enabled - "+n.IPv6Line)
		} else {
			v6 = append(v6, n.Name+": Disabled")
		}
	}
	if iss.Len() == 0 {
		return "Checked", false, strings.Join(v6, ""), strings.Join(v6, "\n")
	}
	return iss.String(), true, strings.Join(v6, ""), strings.Join(v6, "\n")
}

// nativeModules reproduces find_liz_modules plus the per-module version and
// service state of print_liz_module_logs.
func nativeModules(dirs []NativeModuleDir) []Module {
	byKey := map[string]Module{}
	for _, d := range dirs {
		base := ""
		n := d.Name
		switch {
		case n == "lizstats":
			base = "LizStats"
		case n == "lizanalyzer":
			base = "LizAnalyzer"
		case strings.HasPrefix(n, "lizcollector"):
			base = "LizCollector"
		case n == "lizloader":
			base = "LizLoader"
		case n == "lizadmin-mobile":
			base = "LizAdminMobile"
		case n == "lizadmin":
			base = "LizAdmin"
		case strings.HasPrefix(n, "lizapi"):
			base = "LizApi"
		case n == "lizcustomized":
			base = "Customized"
		case n == "liz-lizlogbackup":
			base = "LizLogBackup"
		case n == "sso":
			base = "CAS"
		case n == "webop":
			base = "WebOP"
		case n == "assetmanager":
			base = "3D"
		}
		if base == "" {
			continue
		}
		key := base
		if strings.HasPrefix(n, "liz") && n != "liz-lizlogbackup" {
			if suf := strings.TrimPrefix(n, strings.ToLower(base)); suf != n {
				key = base + suf
			}
		}
		m := Module{Name: key, Dir: n, Port: d.Port}
		m.VersionText = d.Version
		if d.Version == "" {
			m.VersionText = "Version file not found"
		}
		m.VersionText = Text(m.VersionText)
		m.Version = verWordRe.FindString(m.VersionText)
		m.Service = firstLine(Text(d.Active), 40)
		byKey[key] = m
	}
	keys := make([]string, 0, len(byKey))
	for k := range byKey {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]Module, 0, len(keys))
	for _, k := range keys {
		out = append(out, byKey[k])
	}
	return out
}

// ScriptStatus is the script's colour rule (print_summary_table), bugs included:
// "FAIL" and "주의" are case- and language-sensitive and "초과" is only matched
// in Korean; anything else is blue.
func ScriptStatus(result string) Status {
	switch {
	case strings.Contains(result, "FAIL"), strings.Contains(result, "조회 실패"),
		strings.Contains(result, "주의"), strings.Contains(result, "Verification failed"):
		return StatusFail
	case strings.Contains(result, "점검 불필요"), strings.Contains(result, "초과"),
		strings.Contains(result, "Check not required"), strings.Contains(result, "UnKnown"),
		strings.Contains(result, "N/A"), strings.Contains(result, "NONE"):
		return StatusWarn
	}
	return StatusOK
}

// NewItem builds a row from a value written the way the script writes it into
// the HTML (with its <br>/<li>), so it reads exactly like a parsed row: same
// colour rule, catalog flags, text conversion and masking.
func NewItem(key, result, note string) Item {
	return fillItem(key, ScriptStatus(result), Text(result), Text(note), func(string, ...any) {})
}

// NewReport wraps rows checked by rtaskmgr itself in a Report, so the same
// findings, groups and comparison apply.
func NewReport(host, role, date string, items []Item, mods []Module) *Report {
	if mods == nil {
		mods = []Module{}
	}
	r := &Report{Format: FormatVersion, Host: host, Role: role, Date: date,
		Groups: map[string][]string{}, Warnings: []string{}, Items: items,
		Modules: mods, Sections: []Section{}, Versions: []Version{}}
	secs := map[int]int{}
	for _, it := range items {
		secs[it.Section]++
	}
	var nos []int
	for n := range secs {
		nos = append(nos, n)
	}
	sort.Ints(nos)
	for _, n := range nos {
		r.Sections = append(r.Sections, Section{No: n, Title: sectionTitles[n], Rows: secs[n]})
	}
	r.buildGroups()
	r.Apply(DefaultRules())
	return r
}

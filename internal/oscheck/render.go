package oscheck

import (
	"bytes"
	"fmt"
	"html"
	"sort"
	"strconv"
	"strings"
)

// HTML export: the built-in check written as the same report the field script
// produces (head, CSS, "OS Check Report" header, one "<Title> Maintenance Result"
// table per section with List | Result | Note rows and status-ok/warn/fail
// classes, collapsible detail blocks), so people and tools that exchange those
// files — and Parse — read it unchanged. Unlike the script every value is
// HTML-escaped, and rows carry rtaskmgr's canonical keys.

// DetailEntry is one labelled block of a section's detail area.
type DetailEntry struct {
	Label string
	Value string
}

// sectionDetail is the script's detail block of each section: element id, button
// text and heading.
var sectionDetail = map[int][3]string{
	1: {"os-check-list", "Show OS Maintenance List", "OS Maintenance List"},
	2: {"liz-check-list", "Show Liz v10 Maintenance List", "Liz v10 Maintenance List"},
	3: {"keepalived-check-list", "Keepalived Maintenance List Print", "Keepalived Maintenance List"},
	4: {"kafka-check-list", "KAFKA Maintenance List Print", "KAFKA Maintenance List"},
	5: {"mariadb-check-list", "MariaDB Maintenance List Print", "MariaDB Maintenance List"},
	6: {"clickhouse-check-list", "ClickHouse Maintenance List Print", "ClickHouse Maintenance List"},
	7: {"redis-check-list", "Redis Maintenance List Print", "Redis Maintenance List"},
	8: {"redis-sentinel-check-list", "Redis Sentinel Maintenance List Print", "Redis Sentinel Maintenance List"},
}

// detailVars lists, per section, the label the script prints and the collected
// variable it comes from. Only variables the role collected appear.
var detailVars = map[int][][2]string{
	1: {{"Hostname", "host_info"}, {"OS Version", "os_version"}, {"Kernel Version", "kernel_version"}, {"Uptime", "uptime_info"},
		{"CPU Info", "cpu_info"}, {"Memory Info", "mem_info"}, {"Swap Memory Usage Summary", "mem_swap_info"},
		{"resolv.conf", "resolv_info"}, {"ulimit", "ulimit_info"}, {"/etc/hosts", "hosts_info"}, {"Disk Usage (df)", "df_th"},
		{"Network Interface Status", "@nics"}, {"IPv6 Status", "@ipv6"},
		{"firewall Setting", "firewall_info"}, {"iptables Setting", "iptables_info"}, {"iptables NAT Setting", "iptables_nat_info"},
		{"route Setting", "route_info"}, {"ntp Running Result", "ntp_info"}, {"ntp connect Result", "ntp_connect_info"},
		{"ntp Setting", "ntp_setting"}, {"FD LIST", "fd_top20"}},
	2: {{"Connect Strings", "connect_string_list"}, {"Device Monitoring", "active_device_check"}, {"Point Monitoring", "active_checkpoint_check"},
		{"Alarm Policy Action Count", "alarm_policy_enable_action_check"}, {"Time To Live Count", "checkpoint_time_to_live_count"},
		{"Time To Live List", "checkpoint_time_to_live_list"}, {"Device Interface Type Count", "device_interface_type"},
		{"Device Type Count", "device_type"}, {"Support Device Driver", "support_device_driver"},
		{"Interval checkpoint", "interval_checkpoint"}, {"Logging_Interval checkpoint", "logging_interval_checkpoint"},
		{"Alarm Count", "alarm_count"}, {"normal_event_alarm", "normal_event_alarm"}, {"warning_event_alarm", "warning_event_alarm"},
		{"minor_event_alarm", "minor_event_alarm"}, {"critical_event_alarm", "critical_event_alarm"}, {"fatal_event_alarm", "fatal_event_alarm"},
		{"sms_alarm_count", "count_SMS"}, {"email_alarm_count", "count_EMAIL"}, {"katok_alarm_count", "count_KATOK"},
		{"slack_alarm_count", "count_SLACK"}, {"device_control_count", "device_control_count"},
		{"meta_data_information", "mariadb_meta_data_information"}, {"API Cache Specify Rule", "mariadb_api_enable_cache_specify_rule"},
		{"Liz Module Failover count", "mariadb_failover_count"}},
	3: {{"Keepalived Version", "keepalived_version"}, {"Keepalived Status", "keepalived_status"}, {"Keepalived Run Time", "keepalived_time"},
		{"Keepalived Restart Count", "keepalived_restart_count"}, {"Keepalived Setting", "keepalived_setting"}, {"Keepalived File List", "keepalived_find_file"}},
	4: {{"KAFKA Version", "kafka_version"}, {"KAFKA Status", "kafka_status"}, {"KAFKA liz.checkvalue.topic", "kafka_checkvalue_role"},
		{"KAFKA Retention Config", "kafka_retention_config"}, {"KAFKA liz.checkvalue.topic Retention Config", "kafka_topic_line"},
		{"KAFKA Brokers", "kafka_brokers_info"}, {"KAFKA Topics", "kafka_topic"}, {"KAFKA Consumer Group & LAG", "kafka_consumer"}},
	5: {{"MariaDB Version", "mariadb_version"}, {"MariaDB Status", "mariadb_status"}, {"MariaDB Role", "mariadb_role"},
		{"Mariadb ACL", "mariadb_acl"}, {"Max Connections", "mariadb_max_connection"}, {"Session Timeout Info", "mariadb_timeout"},
		{"Sleep Process List", "mariadb_sleep_list"}, {"MariaDB Incoming Addresses", "mariadb_wsrep_status"}, {"MariaDB DIR", "mariadb_dir_check"},
		{"Galera Cluster Status", "galera_status"}, {"Galera Cluster Info", "galera_info"}, {"Galera Port Status", "galera_listen_port"}},
	6: {{"ClickHouse Version", "clickhouse_version"}, {"ClickHouse Status", "clickhouse_status"}, {"ClickHouse Engine", "clickhouse_engine_rows"},
		{"ClickHouse max_thread", "clickhouse_max_threads"}, {"ClickHouse CPU Limit", "clickhouse_cpu_limit"},
		{"ClickHouse Cluster Size", "clickhouse_cluster_size"}, {"ClickHouse DB List", "clickhouse_db_list"},
		{"ClickHouse Table List", "clickhouse_table_list"}, {"Daily Data Size", "clickhouse_daily_data_size"},
		{"Total Data Size", "row_total_data_size"}, {"Today total of collected monitoring checkpoints", "clickhouse_today_checkpoint_count"},
		{"Monthly total of collected monitoring checkpoints", "clickhouse_monthly_checkpoint_count"},
		{"Daily average number of checkpoints collected this month", "clickhouse_month_checkpoint_count"},
		{"Clickhouse Data DIR SIZE", "clickhouse_dir_size_check"}},
	7: {{"Redis Version", "redis_version"}, {"Redis Status", "redis_status"}, {"Redis Role", "redis_role"}, {"Redis Info", "redis_info"}},
	8: {{"Redis Sentinel Version", "redis_sentinel_version"}, {"Redis Sentinel Status", "redis_sentinel_status"},
		{"Redis Sentinel Role", "redis_sentinel_role"}, {"Redis Sentinel Info", "redis_sentinel_info"}},
}

// NativeDetails builds each section's detail area from the collected values.
// They are unmasked (like the script's report) and never go into the JSON.
func NativeDetails(raw NativeRaw) map[int][]DetailEntry {
	out := map[int][]DetailEntry{}
	for sec, vars := range detailVars {
		for _, lv := range vars {
			var val string
			ok := true
			switch lv[1] {
			case "@nics":
				var ls []string
				for _, n := range raw.NICs {
					ls = append(ls, fmt.Sprintf("%s: speed=%sMbps, link=%s", n.Name, n.Speed, n.Link))
				}
				val, ok = strings.Join(ls, "\n"), len(raw.NICs) > 0
			case "@ipv6":
				_, _, _, val = nicRows(raw.NICs)
				ok = len(raw.NICs) > 0
			default:
				val, ok = raw.V[lv[1]]
			}
			if ok {
				out[sec] = append(out[sec], DetailEntry{Label: lv[0], Value: val})
			}
		}
	}
	return out
}

const reportHead = `<!DOCTYPE html>
<html lang='en'>
<head>
    <meta charset="UTF-8">
    <title>OS Check Report</title>
    <style>
        body { font-family: Arial, sans-serif; }
        h1, h2 { color: #333; }

        /* 문제 없는 항목 (Checked) → 하늘색 */
        .status-ok    { color: #0B5EAA; }
        /* 주의 깊게 볼 항목 (점검 불필요 등) → 녹색 */
        .status-warn  { color: green; }
        /* 실패 / 조회 실패 → 빨간색 */
        .status-fail  { color: red; }

        pre { background-color: #f4f4f4; padding: 10px; border: 1px solid #ddd; white-space: pre-wrap; }
        .toggle-section { margin-bottom: 20px; }
        .hidden { display: none; }
    </style>
    <script>
        function toggleSection(sectionId) {
            var section = document.getElementById(sectionId);
            if (section.classList.contains('hidden')) {
                section.classList.remove('hidden');
            } else {
                section.classList.add('hidden');
            }
        }
    </script>
</head>
<body>
`

// esc escapes a value for the report: entities for markup characters, and a
// <br> at each line break so cells keep their lines (Text reverses both).
func esc(s string) string {
	return strings.ReplaceAll(html.EscapeString(s), "\n", "<br>\n")
}

// pre escapes text shown inside <pre> (line breaks stay as they are).
func pre(s string) string { return html.EscapeString(s) }

// RenderHTML writes r as a field-script report. Row values are the unmasked ones
// when r was built in this process (masked after a JSON round trip).
func RenderHTML(r *Report) []byte {
	var b bytes.Buffer
	b.WriteString(reportHead)
	fmt.Fprintf(&b, "    <h1>OS Check Report - %s - %s - (%s)</h1>\n", pre(r.Date), pre(r.Host), pre(r.Role))
	fmt.Fprintf(&b, "    <h1>Start Time : %s</h1>\n", pre(r.StartTime))
	b.WriteString("  <h2>Display result.</h2>\n")

	bySec := map[int][]Item{}
	for _, it := range r.Items {
		bySec[it.Section] = append(bySec[it.Section], it)
	}
	var secs []int
	for s := range bySec {
		secs = append(secs, s)
	}
	sort.Ints(secs)
	modulesDone := false
	for _, s := range secs {
		items := bySec[s]
		sort.SliceStable(items, func(i, j int) bool { return versionLess(items[i].Key, items[j].Key) })
		title := sectionTitles[s]
		if title == "" {
			title = "Group " + strconv.Itoa(s)
		}
		fmt.Fprintf(&b, "  <h2>%s Maintenance Result</h2>\n", title)
		b.WriteString("  <table border='1' cellspacing='0' cellpadding='5'>\n")
		b.WriteString("    <thead><tr><th>List</th><th>Result</th><th>Note</th></tr></thead>\n")
		b.WriteString("    <tbody>\n")
		for _, it := range items {
			b.WriteString("      <tr>\n")
			fmt.Fprintf(&b, "        <td>%s</td>\n", pre(it.Key))
			fmt.Fprintf(&b, "        <td class=\"status-%s\">%s</td>\n", it.Status, esc(it.RawResult()))
			fmt.Fprintf(&b, "        <td>%s</td>\n", esc(it.Note))
			b.WriteString("      </tr>\n")
		}
		b.WriteString("    </tbody>\n")
		b.WriteString("    <tfoot>\n")
		b.WriteString("      <tr><td colspan=\"3\">\n")
		writeReasons(&b, items)
		if s == 2 {
			writeModules(&b, r.Modules)
			modulesDone = true
		}
		writeDetail(&b, s, r.Details[s])
		b.WriteString("      </td></tr>\n")
		b.WriteString("    </tfoot>\n")
		b.WriteString("  </table>\n")
	}
	if !modulesDone && len(r.Modules) > 0 {
		writeModules(&b, r.Modules)
	}
	b.WriteString("</body>\n</html>\n")
	return b.Bytes()
}

// writeReasons lists why failed rows failed (the script has no such block).
func writeReasons(b *bytes.Buffer, items []Item) {
	var n int
	for _, it := range items {
		if it.Reason != "" {
			n++
		}
	}
	if n == 0 {
		return
	}
	b.WriteString("  <div class=\"fail-reasons\">\n    <strong>실패 원인 / Why it failed</strong>\n    <ul>\n")
	for _, it := range items {
		if it.Reason != "" {
			fmt.Fprintf(b, "      <li class=\"status-fail\">%s: %s</li>\n", pre(it.Key), pre(it.Reason))
		}
	}
	b.WriteString("    </ul>\n  </div>\n")
}

func writeModules(b *bytes.Buffer, mods []Module) {
	b.WriteString("  <div class=\"toggle-section\">\n")
	b.WriteString("    <button onclick=\"toggleSection('liz-module-list')\">Show Liz Modules</button>\n")
	b.WriteString("    <div id=\"liz-module-list\" class=\"hidden\">\n      <h3>Liz Module List</h3>\n      <ul>\n")
	for _, m := range mods {
		fmt.Fprintf(b, "        <li>%s (%s)</li>\n", pre(m.Name), pre(m.Dir))
	}
	b.WriteString("      </ul>\n    </div>\n  </div>\n")
	b.WriteString("  <div class=\"toggle-section\">\n")
	b.WriteString("    <button onclick=\"toggleSection('liz-logs')\">Liz Module logs print</button>\n")
	b.WriteString("    <div id=\"liz-logs\" class=\"hidden\">\n      <h3>Liz Module Logs</h3>\n")
	for _, m := range mods {
		fmt.Fprintf(b, "      <h4>%s (%s)</h4>\n", pre(m.Name), pre(m.Dir))
		b.WriteString("      <pre><strong>Directory:<br></strong>\n      </pre>\n")
		fmt.Fprintf(b, "      <pre><strong>Version:</strong> %s</pre>\n", pre(m.VersionText))
		fmt.Fprintf(b, "      <pre><strong>Service Status:</strong> %s</pre>\n", pre(m.Service))
		fmt.Fprintf(b, "      <pre><strong>Port Status (port=%s):</strong></pre>\n", pre(m.Port))
	}
	b.WriteString("    </div>\n  </div>\n")
}

func writeDetail(b *bytes.Buffer, sec int, entries []DetailEntry) {
	d, ok := sectionDetail[sec]
	if !ok || len(entries) == 0 {
		return
	}
	b.WriteString("  <div class=\"toggle-section\">\n")
	fmt.Fprintf(b, "    <button onclick=\"toggleSection('%s')\">%s</button>\n", d[0], d[1])
	fmt.Fprintf(b, "    <div id=\"%s\" class=\"hidden\">\n      <h3>%s</h3>\n", d[0], d[2])
	for _, e := range entries {
		fmt.Fprintf(b, "      <pre><strong>%s:</strong>\n%s</pre>\n", pre(e.Label), pre(e.Value))
	}
	b.WriteString("    </div>\n  </div>\n")
}

// versionLess orders keys like `sort -V` does for the script: by the section
// and row numbers, then by name.
func versionLess(a, b string) bool {
	na, nb := keyNums(a), keyNums(b)
	for i := 0; i < 2; i++ {
		if na[i] != nb[i] {
			return na[i] < nb[i]
		}
	}
	return a < b
}

func keyNums(k string) [2]int {
	id, _, _ := strings.Cut(k, "_")
	x, y, _ := strings.Cut(id, "-")
	a, _ := strconv.Atoi(x)
	c, _ := strconv.Atoi(y)
	return [2]int{a, c}
}

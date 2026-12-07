// Package oscheck reads the HTML report written by the MK119 field check script
// (mk119_service_check.sh, maintained by DevOps) and turns it into structured data:
// every summary row with its status, the module inventory, and the four groups the
// QA view needs — A versions, B what is wrong right now, C operating scale, D
// configuration.
//
// It depends on the standard library only, so other Go programs (the patchmap
// server) can import it as is. It never needs the script itself: the report is the
// contract. Rows the catalog does not know, rows that are missing and markup that
// does not match the script's generator are reported as "형식 다름" warnings instead
// of being guessed at.
package oscheck

import "strings"

// Kind is what an item says about the server.
type Kind string

const (
	KindVersion Kind = "version" // group A
	KindScale   Kind = "scale"   // group C
	KindConfig  Kind = "config"  // group D
	KindState   Kind = "state"   // running state; shows up in B only when abnormal
	KindUnknown Kind = "unknown" // not in the catalog
)

// Spec is the catalog entry of one summary row.
type Spec struct {
	ID   string // number part, "1-2"
	Key  string // canonical key as the script prints it, "1-2_OS_Version"
	Kind Kind
	// Volatile values change between two runs minutes apart (uptime, counters,
	// LAG). They are kept apart when two reports are compared.
	Volatile bool
	// PerHost values legitimately differ between servers of one cluster (hostname,
	// NIC names, CPU count). They are left out of the cross-server comparison.
	PerHost bool
	// Sensitive values (connection strings, ACLs, hosts, addresses) are masked in
	// the JSON output.
	Sensitive bool
	// Optional rows exist only in some script versions or roles; their absence is
	// not a format warning.
	Optional bool
	// Aliases are other spellings the script has used for the same row.
	Aliases []string
}

// catalog lists the rows of mk119_service_check.sh (copy of 2026-04-01, 100 keys)
// under rtaskmgr's keys. The script gives two rows each the numbers 1-13, 1-14
// and 2-5 and misspells two keys; the canonical keys renumber/fix those and keep
// the script's spelling as an alias, so old reports still map onto them.
var catalog = []Spec{
	{ID: "1-1", Key: "1-1_Hostname", Kind: KindConfig, PerHost: true},
	{ID: "1-2", Key: "1-2_OS_Version", Kind: KindVersion},
	{ID: "1-3", Key: "1-3_Kernel_Version", Kind: KindVersion},
	{ID: "1-4", Key: "1-4_Uptime", Kind: KindState, Volatile: true, PerHost: true},
	{ID: "1-5", Key: "1-5_CPU_info", Kind: KindScale, PerHost: true},
	{ID: "1-6", Key: "1-6_memory_info", Kind: KindScale, PerHost: true},
	{ID: "1-7", Key: "1-7_swap_memory_info", Kind: KindState, PerHost: true},
	{ID: "1-8", Key: "1-8_resolv", Kind: KindConfig},
	{ID: "1-9", Key: "1-9_ulimit_info", Kind: KindConfig},
	{ID: "1-10", Key: "1-10_hosts_file", Kind: KindConfig},
	{ID: "1-11", Key: "1-11_hosts", Kind: KindConfig, Sensitive: true},
	{ID: "1-12", Key: "1-12_disk_info", Kind: KindScale, Volatile: true, PerHost: true},
	{ID: "1-13", Key: "1-13_NIC_status", Kind: KindState, PerHost: true},
	{ID: "1-22", Key: "1-22_firewall_info", Kind: KindConfig, Aliases: []string{"1-13_firewall_info"}},
	{ID: "1-14", Key: "1-14_IPV6_status", Kind: KindConfig, PerHost: true, Sensitive: true},
	{ID: "1-23", Key: "1-23_iptables_info", Kind: KindConfig, Aliases: []string{"1-14_iptables_info"}},
	{ID: "1-15", Key: "1-15_iptables_nat_info", Kind: KindConfig},
	{ID: "1-16", Key: "1-16_route_info", Kind: KindConfig},
	{ID: "1-17", Key: "1-17_ntp_info", Kind: KindState, PerHost: true},
	{ID: "1-18", Key: "1-18_ntp_connect_info", Kind: KindState, PerHost: true},
	{ID: "1-19", Key: "1-19_ntp_setting", Kind: KindConfig},
	{ID: "1-20", Key: "1-20_message_log", Kind: KindState, Volatile: true, PerHost: true},
	{ID: "1-21", Key: "1-21_fdlist", Kind: KindState, Volatile: true, PerHost: true, Optional: true},

	{ID: "2-1", Key: "2-1_Liz_Connect_Strings", Kind: KindConfig, Sensitive: true},
	{ID: "2-2", Key: "2-2_Liz_Device", Kind: KindScale},
	{ID: "2-3", Key: "2-3_Liz_Checkpoint", Kind: KindScale},
	{ID: "2-4", Key: "2-4_alarm_policy_enable_action_check", Kind: KindScale},
	{ID: "2-5", Key: "2-5_Liz_Checkpoint_Time_To_Live_Count", Kind: KindScale},
	{ID: "2-25", Key: "2-25_Liz_Checkpoint_Time_To_Live_List", Kind: KindScale, Optional: true, Aliases: []string{"2-5_Liz_Checkpoint_Time_To_Live_List"}},
	{ID: "2-6", Key: "2-6_Liz_Interface_Type", Kind: KindScale},
	{ID: "2-7", Key: "2-7_Liz_Device_type_Count", Kind: KindScale},
	{ID: "2-8", Key: "2-8_Liz_Support_Device_Driver_Count", Kind: KindScale},
	{ID: "2-9", Key: "2-9_Liz_Alarm_Count", Kind: KindScale, Volatile: true},
	{ID: "2-10", Key: "2-10_Liz_Check_Interval", Kind: KindScale},
	{ID: "2-11", Key: "2-11_Liz_Logging_Interval", Kind: KindScale},
	{ID: "2-12", Key: "2-12_normal_event_alarm", Kind: KindScale, Volatile: true},
	{ID: "2-13", Key: "2-13_warning_event_alarm", Kind: KindScale, Volatile: true},
	{ID: "2-14", Key: "2-14_minor_event_alarm", Kind: KindScale, Volatile: true},
	{ID: "2-15", Key: "2-15_critical_event_alarm", Kind: KindScale, Volatile: true},
	{ID: "2-16", Key: "2-16_fatal_event_alarm", Kind: KindScale, Volatile: true},
	{ID: "2-17", Key: "2-17_sms_alarm_count", Kind: KindScale, Volatile: true},
	{ID: "2-18", Key: "2-18_email_alarm_count", Kind: KindScale, Volatile: true},
	{ID: "2-19", Key: "2-19_katok_alarm_count", Kind: KindScale, Volatile: true},
	{ID: "2-20", Key: "2-20_slack_alarm_count", Kind: KindScale, Volatile: true},
	{ID: "2-21", Key: "2-21_device_control_count", Kind: KindScale, Volatile: true},
	{ID: "2-22", Key: "2-22_Meta_data_Information", Kind: KindConfig},
	{ID: "2-23", Key: "2-23_API_Cache_Specify_Rule_Check", Kind: KindConfig},
	{ID: "2-24", Key: "2-24_Liz_Module_Failover_Check", Kind: KindState, Volatile: true},

	{ID: "3-1", Key: "3-1_Keepalived_version", Kind: KindVersion},
	{ID: "3-2", Key: "3-2_Keepalived_status", Kind: KindState},
	{ID: "3-3", Key: "3-3_Keepalived_run_time", Kind: KindState, Volatile: true, PerHost: true},
	{ID: "3-4", Key: "3-4_Keepalived_restart_count", Kind: KindState, PerHost: true},
	{ID: "3-5", Key: "3-5_Keepalived_setting", Kind: KindConfig, PerHost: true},
	{ID: "3-6", Key: "3-6_Keepalived_find_file", Kind: KindConfig},

	{ID: "4-1", Key: "4-1_KAFKA_version", Kind: KindVersion},
	{ID: "4-2", Key: "4-2_KAFKA_status", Kind: KindState},
	{ID: "4-3", Key: "4-3_KAFKA_Brokers", Kind: KindConfig},
	{ID: "4-4", Key: "4-4_KAFKA_topic", Kind: KindConfig},
	{ID: "4-5", Key: "4-5_KAFKA_Leader", Kind: KindState},
	{ID: "4-6", Key: "4-6_KAFKA_Follower", Kind: KindState},
	{ID: "4-7", Key: "4-7_KAFKA_Retention_Config", Kind: KindConfig},
	{ID: "4-8", Key: "4-8_KAFKA_Retention_Topic", Kind: KindConfig},
	{ID: "4-9", Key: "4-9_KAFKA_Consumer_LAG", Kind: KindState, Volatile: true},
	{ID: "4-10", Key: "4-10_KAFKA_Consumer_Group", Kind: KindState},

	{ID: "5-1", Key: "5-1_MariaDB_version", Kind: KindVersion},
	{ID: "5-2", Key: "5-2_MariaDB_status", Kind: KindState},
	{ID: "5-3", Key: "5-3_MariaDB_Role", Kind: KindState},
	{ID: "5-4", Key: "5-4_MariaDB_ACL_info", Kind: KindConfig, Sensitive: true},
	{ID: "5-5", Key: "5-5_MariaDB_Session_Info", Kind: KindState, Volatile: true},
	{ID: "5-6", Key: "5-6_MariaDB_Max_Session_Count", Kind: KindConfig},
	{ID: "5-7", Key: "5-7_MariaDB_Process_List", Kind: KindState, Volatile: true, PerHost: true, Aliases: []string{"5-7_MariDB_Process_List"}},
	{ID: "5-8", Key: "5-8_MariaDB_Sleep_Process", Kind: KindState, Volatile: true, PerHost: true},
	{ID: "5-9", Key: "5-9_MariaDB_DIR_List", Kind: KindScale, PerHost: true, Optional: true},
	{ID: "5-10", Key: "5-10_MariaDB_Incoming_Addresses", Kind: KindConfig, Sensitive: true, Optional: true},
	{ID: "5-16", Key: "5-16_Galera_status", Kind: KindState},
	{ID: "5-17", Key: "5-17_Galera_Cluster", Kind: KindState},
	{ID: "5-18", Key: "5-18_Galera_Port_Listening", Kind: KindState},

	{ID: "6-1", Key: "6-1_ClickHouse_status", Kind: KindState},
	{ID: "6-2", Key: "6-2_ClickHouse_version", Kind: KindVersion},
	{ID: "6-3", Key: "6-3_ClickHouse_engine", Kind: KindVersion},
	{ID: "6-4", Key: "6-4_ClickHouse_max_thread", Kind: KindConfig, PerHost: true},
	{ID: "6-5", Key: "6-5_ClickHouse_cpu_limit", Kind: KindConfig, Volatile: true, PerHost: true},
	{ID: "6-6", Key: "6-6_ClickHouse_cluster_size", Kind: KindConfig, Aliases: []string{"6-6_ClikckHouse_cluster_size"}},
	{ID: "6-7", Key: "6-7_ClickHouse_db_list", Kind: KindConfig},
	{ID: "6-8", Key: "6-8_ClickHouse_table_list", Kind: KindConfig},
	{ID: "6-9", Key: "6-9_ClickHouse_Daily_Data_Size", Kind: KindScale, Volatile: true, PerHost: true},
	{ID: "6-10", Key: "6-10_ClickHouse_Total_Data_Size", Kind: KindScale, Volatile: true, PerHost: true},
	{ID: "6-11", Key: "6-11_ClickHouse_Today_Total_Count", Kind: KindScale, Volatile: true, PerHost: true},
	{ID: "6-12", Key: "6-12_ClickHouse_Monthly_Total_Count", Kind: KindScale, Volatile: true, PerHost: true},
	{ID: "6-13", Key: "6-13_ClickHouse_Daily_Avg_Count", Kind: KindScale, Volatile: true, PerHost: true},
	{ID: "6-14", Key: "6-14_Clickhouse_DIR_size_check", Kind: KindScale, Volatile: true, PerHost: true},

	{ID: "7-1", Key: "7-1_Redis_Version", Kind: KindVersion},
	{ID: "7-2", Key: "7-2_Redis_status", Kind: KindState},
	{ID: "7-3", Key: "7-3_Redis_Role", Kind: KindState, PerHost: true},
	{ID: "7-4", Key: "7-4_Redis_Info", Kind: KindState, Volatile: true, PerHost: true},

	{ID: "8-1", Key: "8-1_Redis_Sentinel_Version", Kind: KindVersion},
	{ID: "8-2", Key: "8-2_Redis_Sentinel_status", Kind: KindState},
	{ID: "8-3", Key: "8-3_Redis_Sentinel_Role", Kind: KindState},
	{ID: "8-4", Key: "8-4_Redis_Sentinel_Info", Kind: KindState, Volatile: true, PerHost: true},
}

// sectionTitles maps the section number to the title the script prints.
var sectionTitles = map[int]string{
	1: "OS", 2: "Liz", 3: "Keepalived", 4: "KAFKA",
	5: "MariaDB", 6: "ClickHouse", 7: "Redis", 8: "Redis-Sentinel",
}

// statusRows are the middleware "is it running" rows; anything but "active" there
// (when the role checks it at all) means a service is down.
var statusRows = map[string]bool{
	"3-2_Keepalived_status":     true,
	"4-2_KAFKA_status":          true,
	"5-2_MariaDB_status":        true,
	"5-16_Galera_status":        true,
	"6-1_ClickHouse_status":     true,
	"7-2_Redis_status":          true,
	"8-2_Redis_Sentinel_status": true,
}

var byKey = func() map[string]*Spec {
	m := map[string]*Spec{}
	for i := range catalog {
		s := &catalog[i]
		m[strings.ToLower(s.Key)] = s
		for _, a := range s.Aliases {
			m[strings.ToLower(a)] = s
		}
	}
	return m
}()

// byID holds the specs whose number is unique, for rows whose name was misspelt.
var byID = func() map[string]*Spec {
	count := map[string]int{}
	for _, s := range catalog {
		count[s.ID]++
	}
	m := map[string]*Spec{}
	for i := range catalog {
		if count[catalog[i].ID] == 1 {
			m[catalog[i].ID] = &catalog[i]
		}
	}
	return m
}()

// Lookup finds the catalog entry for a key as printed. exact is false when the
// key was matched only by its number (a spelling the catalog does not list).
func Lookup(rawKey string) (spec *Spec, exact bool) {
	if s, ok := byKey[strings.ToLower(rawKey)]; ok {
		return s, true
	}
	id, _, _ := strings.Cut(rawKey, "_")
	if s, ok := byID[id]; ok {
		return s, false
	}
	return nil, false
}

// Catalog returns a copy of every known row.
func Catalog() []Spec {
	out := make([]Spec, len(catalog))
	copy(out, catalog)
	return out
}

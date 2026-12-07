package oscheck

import (
	"strings"
	"testing"
)

func TestShellReproductions(t *testing.T) {
	// kafka-consumer-groups output: blank line, header, rows → paste -sd ": "
	lag := consumerLag("\nGROUP TOPIC PARTITION CURRENT-OFFSET LOG-END-OFFSET LAG CONSUMER-ID\ng t 0 1 1 0 c\ng t 1 5 7 2 c")
	if lag != "LAG:0 2" {
		t.Errorf("lag %q", lag)
	}
	if consumerLag("one line") != "" {
		t.Error("single line")
	}
	p, l := dfRows("Filesystem Type Size Used Avail Use% Mounted on\n/dev/a xfs 1G 1G 1G 85% /\n/dev/b xfs 1G 1G 1G 12% /data\n/dev/c xfs 1G 1G 1G 9% /var")
	if p != "/ - 85%" || l != "/ - 85%<br>\n/data - 12%<br>" {
		t.Errorf("df %q %q", p, l)
	}
	if retentionMS("Topic: x\tConfigs: cleanup.policy=delete,retention.ms=3600000,segment.bytes=1") != "3600000,segment.bytes=1" {
		t.Error("retention.ms split must follow awk -F (rest of the line)")
	}
	if awkCol("liz\tcheckvalue\tReplicatedMergeTree\nliz\tx\tMySQL", 3) != "ReplicatedMergeTree\nMySQL" {
		t.Error("awk $3")
	}
	v, issues, raw, fixed := nicRows([]NativeNIC{{Name: "eth0", Speed: "1000", Link: "up"}, {Name: "eth1", Speed: "-1", Link: "down", IPv6Line: "IP6.ADDRESS[1]: fe80::1/64"}})
	if !issues || !strings.Contains(v, "<li>NIC: Power is off for eth1") || raw != "eth0: Disabledeth1: Enabled - IP6.ADDRESS[1]: fe80::1/64" || !strings.Contains(fixed, "Disabled\neth1") {
		t.Errorf("nic %q %v %q %q", v, issues, raw, fixed)
	}
}

func TestRoleFlags(t *testing.T) {
	if f := RoleFlagsFor("5"); f.MariaDB || f.ClickHouse || !f.Galera || !f.Sentinel || f.Keepalived {
		t.Errorf("coordinator %+v", f)
	}
	if f := RoleFlagsFor("8"); f.OS || f.Opensource {
		t.Errorf("type 8 runs nothing: %+v", f)
	}
	if RoleName("1") != "Primary Server with Log Database #1" || RoleName("x") == "" {
		t.Error("role names")
	}
}

func coordinatorRaw() NativeRaw {
	return NativeRaw{LizType: "5", V: map[string]string{
		"host_info": "server_3", "kernel_version": "4.18.0-372.91.1.el8_6.x86_64",
		"df_th":         "h\n/dev/a xfs 1G 1G 1G 91% /",
		"kafka_status":  "failed",
		"redis_status":  "active",
		"galera_status": "active", "kafka_brokers_info": "[1, 2, 3]",
	}, NICs: []NativeNIC{{Name: "ens33", Speed: "1000", Link: "up"}}}
}

func TestNativeCoordinatorRowsAndCorrections(t *testing.T) {
	items, _ := NativeItems(coordinatorRaw(), "ko")
	r := NewReport("server_3", RoleName("5"), "2026-11-16", items, nil)
	get := func(k string) Item {
		t.Helper()
		it, ok := r.Item(k)
		if !ok {
			t.Fatalf("%s missing", k)
		}
		return it
	}
	if it := get("1-3_Kernel_Version"); it.Status != StatusFail || !strings.HasPrefix(it.Result, "주의") {
		t.Errorf("critical kernel %+v", it)
	}
	if it := get("1-12_disk_info"); it.Status != StatusWarn || it.Corrected != CorrDiskExceeds || !strings.Contains(it.Note, "점검해주세요") {
		t.Errorf("disk %+v", it)
	}
	if it := get("4-2_KAFKA_status"); it.Status != StatusFail || !contains(it.CorrectedFields, "status") {
		t.Errorf("kafka failed must be red: %+v", it)
	}
	if it := get("7-2_Redis_status"); it.Result != "active, but port 5000 not found" || it.Status != StatusFail {
		t.Errorf("redis without port %+v", it)
	}
	if it := get("5-9_MariaDB_DIR_List"); !it.Skipped || !contains(it.CorrectedFields, "presence") {
		t.Errorf("5-9 on coordinator %+v", it)
	}
	if it := get("6-6_ClickHouse_cluster_size"); !it.Skipped || it.Corrected != CorrSkipKey {
		t.Errorf("6-6 skip %+v", it)
	}
	if it := get("2-1_Liz_Connect_Strings"); !it.Skipped {
		t.Errorf("liz rows skipped on coordinator %+v", it)
	}
	if it := get("4-3_KAFKA_Brokers"); !strings.Contains(it.Note, "Standard") {
		t.Errorf("brokers note %q", it.Note)
	}
	if _, ok := r.Item("3-1_Keepalived_version"); !ok {
		t.Error("keepalived skip rows missing")
	}
	if len(r.Warnings) != 0 {
		t.Errorf("warnings %v", r.Warnings)
	}
}

func TestNativeSentinelSkipNoteAndTranslations(t *testing.T) {
	raw := coordinatorRaw()
	raw.LizType = "6" // log database: no sentinel
	items, _ := NativeItems(raw, "en")
	r := NewReport("x", "", "", items, nil)
	if it, _ := r.Item("8-1_Redis_Sentinel_Version"); it.Note == "" || !contains(it.CorrectedFields, "note") {
		t.Errorf("sentinel skip note %+v", it)
	}
	if it, _ := r.Item("4-9_KAFKA_Consumer_LAG"); it.Note == "" || it.Corrected != CorrNoteMissing {
		t.Errorf("4-9 en note %+v", it)
	}
}

func TestCompareIntendedVsMismatch(t *testing.T) {
	sh := &Report{Items: []Item{NewItem("3-2_Keepalived_status", "inactive", "n"), NewItem("4-1_KAFKA_version", "2.7.0", "n")}}
	gi := NewItem("3-2_Keepalived_status", "inactive", "n")
	gi.Status = StatusFail
	gi.correct(CorrStatusDown, "status")
	g := &Report{Items: []Item{gi, NewItem("4-1_KAFKA_version", "2.8.0", "n")}}
	d := CompareWith(sh, g, CompareOptions{ItemsOnly: true})
	if d.Intended != 1 || d.Mismatch != 1 {
		t.Errorf("%+v", d)
	}
	// a corrected status does not excuse a value difference
	gi.Result, gi.raw = "failed", "failed"
	g.Items[0] = gi
	if d := CompareWith(sh, g, CompareOptions{ItemsOnly: true}); d.Mismatch != 2 {
		t.Errorf("uncorrected field must mismatch: %+v", d)
	}
}

func TestNativeModules(t *testing.T) {
	m := nativeModules([]NativeModuleDir{
		{Name: "lizadmin", Version: "LizAdmin v10.2.7", Active: "active", Port: "443"},
		{Name: "lizcollector_bms", Version: "LizCollector v10.2.7", Active: "inactive\nUnknown"},
		{Name: "liz-lizlogbackup", Active: "inactive\nUnknown"},
		{Name: "lizsetup_backup_20260623", Active: "inactive"},
		{Name: "sso", Active: "active", Port: "8443"},
	})
	got := map[string]Module{}
	for _, x := range m {
		got[x.Name] = x
	}
	if len(m) != 4 || got["LizAdmin"].Version != "v10.2.7" || got["LizCollector_bms"].Service != "inactive" ||
		got["LizLogBackup"].VersionText != "Version file not found" || got["CAS"].Port != "8443" {
		t.Errorf("%+v", m)
	}
}

func TestNativeEnvironmentSubstitutesAndReasons(t *testing.T) {
	raw := richRaw("1")
	raw.V["mysql_client"], raw.V["vip_host"], raw.V["kafka_bootstrap"] = "mariadb", "servervip", "server01:9092"
	raw.V["redis_sentinel_status"], raw.V["redis_sentinel_role"], raw.V["redis_sentinel_info"] = "inactive", "", ""
	items, _ := NativeItems(raw, "ko")
	r := NewReport("server01", RoleName("1"), "", items, nil)
	if it, _ := r.Item("5-1_MariaDB_version"); !strings.Contains(it.Corrected, "mariadb") || !contains(it.CorrectedFields, "result") {
		t.Errorf("mariadb client %+v", it)
	}
	if it, _ := r.Item("2-1_Liz_Connect_Strings"); !strings.Contains(it.Corrected, "VIP") {
		t.Errorf("vip %+v", it)
	}
	if it, _ := r.Item("4-4_KAFKA_topic"); !strings.Contains(it.Corrected, "advertised") {
		t.Errorf("kafka %+v", it)
	}
	if it, _ := r.Item("8-3_Redis_Sentinel_Role"); !strings.Contains(it.Reason, "Sentinel 이 실행 중이 아니") {
		t.Errorf("sentinel reason %+v", it)
	}
	if f, ok := finding(r, "8-3_Redis_Sentinel_Role", ""); !ok || f.Reason == "" {
		t.Errorf("finding carries the reason: %+v", f)
	}
	if !strings.Contains(string(RenderHTML(r)), "8-3_Redis_Sentinel_Role: Redis Sentinel") {
		t.Error("reason not in the HTML")
	}
	// on logan-like servers nothing is substituted
	items, _ = NativeItems(richRaw("1"), "ko")
	for _, it := range items {
		if strings.Contains(it.Corrected, "mariadb 명령") || strings.Contains(it.Corrected, "advertised") {
			t.Errorf("substitution marked without substitution: %s", it.Key)
		}
	}
	raw = richRaw("1")
	raw.V["mysql_pw"], raw.V["mariadb_version"] = "missing", ""
	items, _ = NativeItems(raw, "ko")
	r = NewReport("x", "", "", items, nil)
	if it, _ := r.Item("5-1_MariaDB_version"); !strings.Contains(it.Reason, "startup.sh") {
		t.Errorf("missing credential reason %+v", it)
	}
}

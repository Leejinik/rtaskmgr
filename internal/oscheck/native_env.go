package oscheck

import (
	"strings"
)

// Where a server differs from what the field script assumes (MariaDB 10.11+ has
// only the "mariadb" client; hosts named server01..03 / servervip instead of
// server_1..3 / server_vip), the built-in check queries what the server has and
// marks those rows as intended differences — the script fails on them.

const (
	CorrMariaDBClient = "mysql 명령이 없는 서버(MariaDB 10.11 이상은 mariadb 명령만 있음)에서 sh 는 실패 → mariadb 명령으로 조회"
	CorrVIPName       = "sh 는 server_vip 이름을 고정으로 써서 VIP 이름이 다른 서버에서 실패 → /usr/local/liz/startup.sh 의 VIP 이름으로 조회"
	CorrKafkaHosts    = "sh 는 Kafka 주소를 server_1:9092,server_2:9093,server_3:9094 로 고정해 호스트 이름이 다른 서버에서 실패 → server.properties 의 advertised.listeners 로 조회"
)

const kafkaDefaultBootstrap = "server_1:9092,server_2:9093,server_3:9094"

var mysqlRows = map[string]bool{
	"5-1_MariaDB_version": true, "5-3_MariaDB_Role": true, "5-4_MariaDB_ACL_info": true, "5-5_MariaDB_Session_Info": true,
	"5-6_MariaDB_Max_Session_Count": true, "5-7_MariaDB_Process_List": true, "5-8_MariaDB_Sleep_Process": true,
	"5-10_MariaDB_Incoming_Addresses": true, "5-17_Galera_Cluster": true,
}

var kafkaBrokerRows = map[string]bool{
	"4-4_KAFKA_topic": true, "4-5_KAFKA_Leader": true, "4-6_KAFKA_Follower": true,
	"4-8_KAFKA_Retention_Topic": true, "4-9_KAFKA_Consumer_LAG": true, "4-10_KAFKA_Consumer_Group": true,
}

func usesMySQL(it *Item) bool { return mysqlRows[it.Key] || it.Section == 2 }

// applyEnvironment marks the rows answered through a substitute the script
// does not know about.
func applyEnvironment(items []Item, raw NativeRaw) {
	mariadb := raw.V["mysql_client"] == "mariadb"
	vip := raw.V["vip_host"] != "" && raw.V["vip_host"] != "server_vip"
	kafka := raw.V["kafka_bootstrap"] != "" && raw.V["kafka_bootstrap"] != kafkaDefaultBootstrap
	for i := range items {
		it := &items[i]
		if it.Skipped {
			continue
		}
		if mariadb && usesMySQL(it) {
			it.correct(CorrMariaDBClient, "result", "status")
		}
		if vip && (it.Key == "2-1_Liz_Connect_Strings" || it.Key == "5-17_Galera_Cluster") {
			it.correct(CorrVIPName, "result", "status")
		}
		if kafka && kafkaBrokerRows[it.Key] {
			it.correct(CorrKafkaHosts, "result", "status")
		}
	}
}

func failed(it *Item) bool {
	v := it.RawResult()
	return strings.Contains(v, "Verification failed") || strings.Contains(v, "조회 실패") || v == "FAIL"
}

// applyReasons gives every failed row one line on why, in the operator's terms.
func applyReasons(items []Item, raw NativeRaw) {
	v := raw.V
	for i := range items {
		it := &items[i]
		if it.Skipped || !failed(it) {
			continue
		}
		switch {
		case usesMySQL(it):
			switch {
			case v["mysql_client"] == "none":
				it.Reason = "서버에 mysql·mariadb 명령이 없어 MariaDB 를 조회할 수 없어요"
			case v["mysql_pw"] == "missing":
				it.Reason = "MariaDB root 접속 정보를 서버 설정(/usr/local/liz/startup.sh)에서 찾지 못했어요 — root 로 접속되는지 확인하세요"
			case it.Key == "2-1_Liz_Connect_Strings" || it.Key == "5-17_Galera_Cluster":
				it.Reason = "MariaDB VIP(" + v["vip_host"] + ")로 접속하지 못했어요 — VIP 와 5-2 MariaDB 상태를 확인하세요"
			default:
				it.Reason = "MariaDB 조회가 실패했어요 — 5-2 MariaDB 상태와 root 접속을 확인하세요"
			}
		case it.Section == 4:
			it.Reason = "Kafka 브로커(" + v["kafka_bootstrap"] + ")에 접속하지 못했어요 — 4-2 Kafka 상태를 확인하세요"
		case it.Section == 6:
			if v["ch_pw"] == "missing" {
				it.Reason = "ClickHouse 비밀번호를 users.xml 에서 찾지 못했어요"
			} else {
				it.Reason = "ClickHouse 조회가 실패했어요 — 6-1 ClickHouse 상태를 확인하세요"
			}
		case it.Section == 7:
			it.Reason = "Redis(5000) 조회가 실패했어요 — 7-2 Redis 상태를 확인하세요"
		case it.Section == 8:
			if v["redis_sentinel_status"] != "active" {
				it.Reason = "Redis Sentinel 이 실행 중이 아니에요(8-2) — Sentinel 을 쓰지 않는 구성이면 정상이에요"
			} else {
				it.Reason = "Redis Sentinel(26379) 조회가 실패했어요"
			}
		case it.Section == 3:
			it.Reason = "Keepalived 정보를 읽지 못했어요 — 3-2 Keepalived 상태를 확인하세요"
		default:
			it.Reason = "조회가 실패했어요"
		}
	}
}

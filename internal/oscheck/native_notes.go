// Code generated from mk119_service_check.sh (2026-04-01) CHECK_DESC_KO/EN/JP; DO NOT EDIT by hand.

package oscheck

// scriptNotes[key][branch][lang]: the Note column the script prints. branch is
// "run" when the role runs the check, "skip" when it prints "Check not required".
var scriptNotes = map[string]map[string]map[string]string{
	"1-1_Hostname": {
		"run": {"ko": "호스트 네임을 조회합니다.", "en": "Check the host name.", "ja": "ホスト名を取得します。"},
	},
	"1-2_OS_Version": {
		"run": {"ko": "운영 체제의 버전을 확인합니다.", "en": "Check the operating system version.", "ja": "オペレーティングシステムのバージョンを取得します。"},
	},
	"1-3_Kernel_Version": {
		"run": {"ko": "운영 체제의 커널 버전을 확인합니다.", "en": "Check the operating system kernel version.", "ja": "オペレーティングシステムのカーネルバージョンを確認します。"},
	},
	"1-4_Uptime": {
		"run": {"ko": "서버가 가동된 시간을 확인합니다.", "en": "Check the server uptime.", "ja": "サーバーの稼働時間を確認します。"},
	},
	"1-5_CPU_info": {
		"run": {"ko": "CPU 사용 정보와 1분, 5분, 15분 최소, 최대, 평균 값을 계산합니다.", "en": "Check CPU usage information and calculate the minimum, maximum, and average values for 1, 5, and 15 minutes.", "ja": "CPU使用情報を確認し、1分、5分、15分の最小、最大、平均値を計算します。"},
	},
	"1-6_memory_info": {
		"run": {"ko": "MEMORY 사용 정보와 최소, 최대, 평균의 요약 정보 계산합니다.", "en": "Check memory usage information and calculate a summary of the minimum, maximum, and average values.", "ja": "メモリ使用情報を確認し、最小、最大、平均値のサマリーを計算します。"},
	},
	"1-7_swap_memory_info": {
		"run": {"ko": "SWAP MEMORY 사용 정보를 표시합니다.", "en": "Display swap memory usage information.", "ja": "スワップメモリの使用情報を表示します。"},
	},
	"1-8_resolv": {
		"run": {"ko": "resolv 파일을 확인합니다. 비어있으면 내용이 없습니다. mariadb의 vip가 failover 되지 않는다면 확인이 필요합니다.", "en": "Check the resolv file. If it is empty, there is no content. If the VIP of MariaDB does not fail over, this needs to be checked.", "ja": "resolvファイルを確認します。空の場合、内容はありません。MariaDB の VIP がフェイルオーバーしない場合は確認が必要です。"},
	},
	"1-9_ulimit_info": {
		"run": {"ko": "ulimit -n의 결과를 확인합니다.", "en": "Check the result of ulimit -n.", "ja": "ulimit -n の結果を確認します。"},
	},
	"1-10_hosts_file": {
		"run": {"ko": "hosts 파일의 권한, 소유자, 그룹을 확인합니다.", "en": "Check the permissions, owner, and group of the hosts file.", "ja": "hostsファイルの権限、所有者、グループを確認します。"},
	},
	"1-11_hosts": {
		"run": {"ko": "hosts 파일을 확인합니다.", "en": "Check the hosts file.", "ja": "hostsファイルを確認します。"},
	},
	"1-12_disk_info": {
		"run": {"ko": "DISK의 사용량, 타입을 확인합니다. (사용률이 80% 이상이면 디스크 점검이 필요합니다.)", "en": "Check the disk usage and type. (If usage exceeds 80%, disk inspection is required.)", "ja": "ディスクの使用量とタイプを確認します。（使用率が80%を超えている場合はディスクの点検が必要です。）"},
	},
	"1-13_NIC_status": {
		"run": {"ko": "서버에 연결되어 있는 NIC Port와 상태를 확인합니다.", "en": "Check the NIC ports connected to the server and their statuses.", "ja": "サーバーに接続されているNICポートとその状態を確認します。"},
	},
	"1-13_firewall_info": {
		"run": {"ko": "방화벽 정책을 확인합니다. firewall, iptables, ufw 중 하나의 결과 값만 반환되도 됩니다.", "en": "Check the firewall policy. It is sufficient if the result of either firewall, iptables, or ufw is returned.", "ja": "ファイアウォールポリシーを確認します。firewall、iptables、ufw のいずれかの結果が返されれば十分です。"},
	},
	"1-14_IPV6_status": {
		"run": {"ko": "각 NIC의 IPv6 연결 상태를 확인합니다.", "en": "Check the IPv6 connection status of each NIC.", "ja": "各NICのIPv6接続状態を確認します。"},
	},
	"1-14_iptables_info": {
		"run": {"ko": "방화벽 정책을 확인합니다. firewall, iptables, ufw 중 하나의 결과 값만 반환되도 됩니다.", "en": "Check the firewall policy. Returning the result of either firewall, iptables, or ufw is sufficient.", "ja": "ファイアウォールポリシーを確認します。firewall、iptables、ufw のいずれかの結果が返されれば十分です。"},
	},
	"1-15_iptables_nat_info": {
		"run": {"ko": "iptables에서 NAT 설정을 확인합니다.", "en": "Check the NAT settings in iptables.", "ja": "iptables の NAT 設定を確認します。"},
	},
	"1-16_route_info": {
		"run": {"ko": "route 정보를 확인합니다.", "en": "Check the route information.", "ja": "route 情報を確認します。"},
	},
	"1-17_ntp_info": {
		"run": {"ko": "ntp 정보를 확인합니다.", "en": "Check the NTP information.", "ja": "NTP 情報を確認します。"},
	},
	"1-18_ntp_connect_info": {
		"run": {"ko": "ntp 연결 상태를 확인합니다.", "en": "Check the NTP Connection information.", "ja": "NTP 情報を確認します。"},
	},
	"1-19_ntp_setting": {
		"run": {"ko": "ntp 설정 정보를 확인합니다.", "en": "Check the NTP configuration information.", "ja": "NTP の設定情報を確認します。"},
	},
	"1-20_message_log": {
		"run": {"ko": "시스템 메시지 로그에 오류 패턴이 있는지 확인합니다. 패턴은: fail,error,warn,critical,fatal,fault,crash,trace,exception,timeout,panic,denied,refused,corrupt,rollback,reconnect,illegal,unexpected,out of memory,call trace,oom,clock throttled,fsync-ing,not running", "en": "Checks system message logs for error-related patterns. Patterns: fail,error,warn,critical,fatal,fault,crash,trace,exception,timeout,panic,denied,refused,corrupt,rollback,reconnect,illegal,unexpected,out of memory,call trace,oom,clock throttled,fsync-ing,not running", "ja": "システムメッセージログにエラーパターンが含まれているかを確認します。パターン: fail,error,warn,critical,fatal,fault,crash,trace,exception,timeout,panic,denied,refused,corrupt,rollback,reconnect,illegal,unexpected,out of memory,call trace,oom,clock throttled,fsync-ing,not running"},
	},
	"1-21_fdlist": {
		"run": {"ko": "시스템 오픈 파일 개수 및 프로세스별 점유 순위", "en": "Check total open files and top 20 FD-consuming processes", "ja": "ファイル記述子の総数および上位プロセスの使用量確認"},
	},
	"2-1_Liz_Connect_Strings": {
		"run": {"ko": "Liz의 Connect String을 조회합니다.(환경에 따라 값이 변동됩니다.)", "en": "Check the connect strings of Liz. (Values may vary depending on environment.)", "ja": "LizのConnect Stringを確認します。（環境によって値が異なる場合があります。）"},
	},
	"2-2_Liz_Device": {
		"run": {"ko": "Liz에서 활성화된 디바이스를 조회합니다.", "en": "Check the active devices in Liz.", "ja": "Lizで有効なデバイスを確認します。"},
	},
	"2-3_Liz_Checkpoint": {
		"run": {"ko": "Liz에서 활성화된 포인트를 조회합니다.", "en": "Check the active checkpoints in Liz.", "ja": "Lizで有効なチェックポイントを確認します。"},
	},
	"2-4_alarm_policy_enable_action_check": {
		"run": {"ko": "알람에서 제어 명령이 설정된 항목을 조회합니다.", "en": "Check items with control commands set in alarm policies.", "ja": "アラームで制御コマンドが設定されている項目を確認します。"},
	},
	"2-5_Liz_Checkpoint_Time_To_Live_Count": {
		"run": {"ko": "Point에서 Time To Live가 설정되어 있는 Point의 개수를 조회합니다.", "en": "Check the number of checkpoints where Time To Live is set.", "ja": "Time To Liveが設定されているチェックポイントの数を確認します。"},
	},
	"2-5_Liz_Checkpoint_Time_To_Live_List": {
		"run": {"ko": "Time To Live가 설정된 Point의 목록입니다.", "en": "List of points where Time To Live is set.", "ja": "Time To Liveが設定されたポイントの一覧です。"},
	},
	"2-6_Liz_Interface_Type": {
		"run": {"ko": "Device에서 Interface별 개수를 확인합니다.", "en": "Check the number of devices by interface type.", "ja": "デバイスのインターフェイスタイプごとの数を確認します。"},
	},
	"2-7_Liz_Device_type_Count": {
		"run": {"ko": "Device Type의 개수를 조회합니다.", "en": "Check the number of device types.", "ja": "デバイスタイプの数を確認します。"},
	},
	"2-8_Liz_Support_Device_Driver_Count": {
		"run": {"ko": "Support Device Driver의 개수를 조회합니다.", "en": "Check the number of support device drivers.", "ja": "サポートデバイスドライバーの数を確認します。"},
	},
	"2-9_Liz_Alarm_Count": {
		"run": {"ko": "Alarm의 개수를 조회합니다. MetaData 기준으로 가져온 데이터이므로 대략적인 개수입니다.", "en": "Check the number of alarms. The data is approximate based on metadata.", "ja": "アラームの数を確認します。メタデータに基づく概算です。"},
	},
	"2-10_Liz_Check_Interval": {
		"run": {"ko": "checkpoint의 수집 주기를 확인합니다.", "en": "Check the collection interval of checkpoints.", "ja": "checkpointの収集間隔を確認します。"},
	},
	"2-11_Liz_Logging_Interval": {
		"run": {"ko": "checkpoint의 로깅 주기를 확인합니다.", "en": "Check the logging interval of checkpoints.", "ja": "checkpointのログ記録間隔を確認します。"},
	},
	"2-12_normal_event_alarm": {
		"run": {"ko": "1달간 발생한 이벤트 중에서 normal을 검색합니다.", "en": "Search for normal events that occurred in the last month.", "ja": "過去1か月間に発生したnormalイベントを検索します。"},
	},
	"2-13_warning_event_alarm": {
		"run": {"ko": "1달간 발생한 이벤트 중에서 warning을 검색합니다.", "en": "Search for warning events that occurred in the last month.", "ja": "過去1か月間に発生したwarningイベントを検索します。"},
	},
	"2-14_minor_event_alarm": {
		"run": {"ko": "1달간 발생한 이벤트 중에서 warning을 검색합니다.", "en": "Search for minor events that occurred in the last month.", "ja": "過去1か月間に発生したminorイベントを検索します。"},
	},
	"2-15_critical_event_alarm": {
		"run": {"ko": "1달간 발생한 이벤트 중에서 warning을 검색합니다.", "en": "Search for critical events that occurred in the last month.", "ja": "過去1か月間に発生したcriticalイベントを検索します。"},
	},
	"2-16_fatal_event_alarm": {
		"run": {"ko": "1달간 발생한 이벤트 중에서 warning을 검색합니다.", "en": "Search for fatal events that occurred in the last month.", "ja": "過去1か月間に発生したfatalイベントを検索します。"},
	},
	"2-17_sms_alarm_count": {
		"run": {"ko": "sms 알람이 발생한 기록을 조회합니다.", "en": "Check the records of SMS alarms.", "ja": "SMSアラームの記録を確認します。"},
	},
	"2-18_email_alarm_count": {
		"run": {"ko": "email 알람이 발생한 기록을 조회합니다.", "en": "Check the records of email alarms.", "ja": "メールアラームの記録を確認します。"},
	},
	"2-19_katok_alarm_count": {
		"run": {"ko": "katok 알람이 발생한 기록을 조회합니다.", "en": "Check the records of Katok alarms.", "ja": "Katokアラームの記録を確認します。"},
	},
	"2-20_slack_alarm_count": {
		"run": {"ko": "slack 알람이 발생한 기록을 조회합니다.", "en": "Check the records of Slack alarms.", "ja": "Slackアラームの記録を確認します。"},
	},
	"2-21_device_control_count": {
		"run": {"ko": "한달동안 제어 명령을 실행한 기록을 조회합니다.", "en": "Check the records of control commands executed during the last month.", "ja": "過去1か月間に実行された制御コマンドの記録を確認します。"},
	},
	"2-22_Meta_data_Information": {
		"run": {"ko": "로그성 테이블에 대한 사이즈, 레코드 개수를 조회합니다.(대략적인 수량입니다.)", "en": "Check the size and record count of log-type tables. (Approximate count.)", "ja": "ログ系テーブルのサイズとレコード数を確認します。（概算です。）"},
	},
	"2-23_API_Cache_Specify_Rule_Check": {
		"run": {"ko": "api.enable.cache.specify.rule의 상태를 확인합니다. 결과가 0일 경우 옵션을 활성화해주세요.", "en": "Check the status of api.enable.cache.specify.rule. If the result is 0, please enable the option.", "ja": "api.enable.cache.specify.ruleの状態を確認します。結果が0の場合はオプションを有効化してください。"},
	},
	"2-24_Liz_Module_Failover_Check": {
		"run": {"ko": "liz module의 failover 횟수를 확인합니다.", "en": "Check the failover count of Liz modules.", "ja": "Lizモジュールのフェイルオーバー回数を確認します。"},
	},
	"3-1_Keepalived_version": {
		"run": {"ko": "Keepalived의 버전을 확인합니다.", "en": "Check the version of Keepalived.", "ja": "Keepalivedのバージョンを確認します。"},
		"skip": {"ko": "single 환경에서는 제외됩니다.", "en": "Excluded in single server environment.", "ja": "single環境では除外されます。"},
	},
	"3-2_Keepalived_status": {
		"run": {"ko": "Keepalived의 활성화 상태를 확인합니다.", "en": "Check the activation status of Keepalived.", "ja": "Keepalivedのアクティブ状態を確認します。"},
		"skip": {"ko": "single 환경에서는 제외됩니다.", "en": "Excluded in single server environment.", "ja": "single環境では除外されます。"},
	},
	"3-3_Keepalived_run_time": {
		"run": {"ko": "Keepavlied의 mariadb_check.sh의 실행 시간을 확인합니다.", "en": "Check the execution time of Keepalived's mariadb_check.sh.", "ja": "Keepalivedのmariadb_check.shの実行時間を確認します。"},
		"skip": {"ko": "single 환경에서는 제외됩니다.", "en": "Excluded in single server environment.", "ja": "single環境では除外されます。"},
	},
	"3-4_Keepalived_restart_count": {
		"run": {"ko": "message 파일이 생성된 날짜로부터 현재까지 Keepalived의 VIP fail over의 횟수를 보여줍니다.", "en": "Show the number of Keepalived VIP failovers since the message file was created.", "ja": "messageファイルの作成日から現在までのKeepalivedのVIPフェイルオーバー回数を表示します。"},
		"skip": {"ko": "single 환경에서는 제외됩니다.", "en": "Excluded in single server environment.", "ja": "single環境では除外されます。"},
	},
	"3-5_Keepalived_setting": {
		"run": {"ko": "Keepalived의 설정 파일을 확인합니다.", "en": "Check the configuration file of Keepalived.", "ja": "Keepalivedの設定ファイルを確認します。"},
		"skip": {"ko": "single 환경에서는 제외됩니다.", "en": "Excluded in single server environment.", "ja": "single環境では除外されます。"},
	},
	"3-6_Keepalived_find_file": {
		"run": {"ko": "Keepalived의 스크립트 파일을 확인합니다.", "en": "Check the script files of Keepalived.", "ja": "Keepalivedのスクリプトファイルを確認します。"},
		"skip": {"ko": "single 환경에서는 제외됩니다.", "en": "Excluded in single server environment.", "ja": "single環境では除外されます。"},
	},
	"4-1_KAFKA_version": {
		"run": {"ko": "KAFKA의 버전을 확인합니다.", "en": "Check the version of KAFKA.", "ja": "KAFKAのバージョンを確認します。"},
	},
	"4-2_KAFKA_status": {
		"run": {"ko": "KAFKA의 활성화 상태를 확인합니다.", "en": "Check the activation status of KAFKA.", "ja": "KAFKAのアクティブ状態を確認します。"},
	},
	"4-3_KAFKA_Brokers": {
		"run": {"ko": "KAFKA brokers의 값을 조회합니다.", "en": "Check the value of KAFKA brokers.", "ja": "KAFKAのBrokersの値を確認します。"},
	},
	"4-4_KAFKA_topic": {
		"run": {"ko": "KAFKA의 topic을 확인합니다.", "en": "Check the topics of KAFKA.", "ja": "KAFKAのトピックを確認します。"},
	},
	"4-5_KAFKA_Leader": {
		"run": {"ko": "KAFKA의 Leader를 확인합니다.", "en": "Check the Leader of KAFKA.", "ja": "KAFKAのLeaderを確認します。"},
	},
	"4-6_KAFKA_Follower": {
		"run": {"ko": "KAFKA의 Follower 확인합니다.", "en": "Check the Followers of KAFKA.", "ja": "KAFKAのFollowerを確認します。"},
	},
	"4-7_KAFKA_Retention_Config": {
		"run": {"ko": "KAFKA 기본 설정의 Retention 설정을 확인합니다.", "en": "Check the retention settings in KAFKA’s basic configuration.", "ja": "KAFKAの基本設定のRetention設定を確認します。"},
	},
	"4-8_KAFKA_Retention_Topic": {
		"run": {"ko": "KAFKA liz.checkvalue.topic의 저장 주기를 확인합니다. (설정 값에 따라 ms, m, h로 나뉩니다.)", "en": "Check the retention period of KAFKA liz.checkvalue.topic. (The setting unit may vary: ms, m, or h.)", "ja": "KAFKAのliz.checkvalue.topicの保存期間を確認します。（設定値はms、m、hで異なる場合があります。）"},
	},
	"4-9_KAFKA_Consumer_LAG": {
		"run": {"ko": "KAFKA Consumer liz loader의 LAG를 확인합니다."},
	},
	"4-10_KAFKA_Consumer_Group": {
		"run": {"ko": "KAFKA Consumer All Group을 확인합니다."},
	},
	"5-1_MariaDB_version": {
		"run": {"ko": "Mariadb의 버전을 확인합니다.", "en": "Check the version of MariaDB.", "ja": "MariaDBのバージョンを確認します。"},
	},
	"5-2_MariaDB_status": {
		"run": {"ko": "Mariadb의 활성화 상태를 확인합니다.", "en": "Check the activation status of MariaDB.", "ja": "MariaDBのアクティブ状態を確認します。"},
	},
	"5-3_MariaDB_Role": {
		"run": {"ko": "Mariadb의 Role을 확인합니다. 1-Joining, 2-Donor/Desynced, 3-Joined, 4-Synced", "en": "Check the role of MariaDB. 1-Joining, 2-Donor/Desynced, 3-Joined, 4-Synced.", "ja": "MariaDBのロールを確認します。1-Joining, 2-Donor/Desynced, 3-Joined, 4-Synced。"},
	},
	"5-4_MariaDB_ACL_info": {
		"run": {"ko": "Mariadb의 ACL을 확인합니다. Password는 invalid만 표시되고 나머지는 마스킹 처리됩니다.", "en": "Check the ACL of MariaDB. Only invalid passwords will be shown; others will be masked.", "ja": "MariaDBのACLを確認します。パスワードはinvalidのみ表示され、その他はマスクされます。"},
	},
	"5-5_MariaDB_Session_Info": {
		"run": {"ko": "Mariadb의 Session Time을 조회합니다.", "en": "Check the session time of MariaDB.", "ja": "MariaDBのセッション時間を確認します。"},
	},
	"5-6_MariaDB_Max_Session_Count": {
		"run": {"ko": "Mariadb의 Max Connection의 개수를 조회합니다.", "en": "Check the maximum number of connections for MariaDB.", "ja": "MariaDBの最大接続数を確認します。"},
	},
	"5-7_MariDB_Process_List": {
		"run": {"ko": "Mariadb의 PROCESSLIST를 확인합니다.", "en": "Check the PROCESSLIST of MariaDB.", "ja": "MariaDBのPROCESSLISTを確認します。"},
	},
	"5-8_MariaDB_Sleep_Process": {
		"run": {"ko": "Mariadb의 PROCESSLIST trancation lock중 command가 Sleep이 아니고 지속시간이 60초 초과인 PROCESS를 검사합니다. 결과가 없으면 이상 없습니다.", "en": "Check MariaDB PROCESSLIST for transactions where the command is not Sleep and duration exceeds 60 seconds. No result means normal.", "ja": "MariaDBのPROCESSLISTで、コマンドがSleepでなく、60秒を超えるトランザクションを確認します。結果がなければ正常です。"},
	},
	"5-9_MariaDB_DIR_List": {
		"run": {"ko": "Mariadb의 디렉토리, 용량을 조회합니다.", "en": "Check the directory and size of MariaDB.", "ja": "MariaDBのディレクトリと容量を確認します。"},
	},
	"5-10_MariaDB_Incoming_Addresses": {
		"run": {"ko": "MariaDB Galera Cluster에서 현재 노드로 유입되는 wsrep Incoming Addresses를 확인합니다.", "en": "Checks the wsrep incoming addresses for the current node in the MariaDB Galera Cluster.", "ja": "MariaDB Galera クラスタにおいて、現在ノードの wsrep Incoming Addresses を確認します。"},
	},
	"5-16_Galera_status": {
		"run": {"ko": "Galera의 활성화 상태를 확인합니다.", "en": "Check the activation status of Galera.", "ja": "Galeraのアクティブ状態を確認します。"},
		"skip": {"ko": "Server-1, Server-2, single 환경에서는 제외됩니다.", "en": "Excluded in Server-1, Server-2, and single environments.", "ja": "Server-1, Server-2, single環境では除外されます。"},
	},
	"5-17_Galera_Cluster": {
		"run": {"ko": "Galera Cluster 상태를 확인합니다.", "en": "Check the status of the Galera Cluster.", "ja": "Galera Clusterの状態を確認します。"},
		"skip": {"ko": "Server-1, Server-2, single 환경에서는 제외됩니다.", "en": "Excluded in Server-1, Server-2, and single environments.", "ja": "Server-1, Server-2, single環境では除外されます。"},
	},
	"5-18_Galera_Port_Listening": {
		"run": {"ko": "Galera 프로세스의 Port를 확인합니다.", "en": "Check the port of the Galera process.", "ja": "Galeraプロセスのポートを確認します。"},
		"skip": {"ko": "Server-1, Server-2, single 환경에서는 제외됩니다.", "en": "Excluded in Server-1, Server-2, and single environments.", "ja": "Server-1, Server-2, single環境では除外されます。"},
	},
	"6-1_ClickHouse_status": {
		"run": {"ko": "Clickhouse의 활성화 상태를 확인합니다.", "en": "Check the activation status of ClickHouse.", "ja": "ClickHouseのアクティブ状態を確認します。"},
		"skip": {"ko": "single 환경에서는 제외됩니다.", "en": "Excluded in single server environment.", "ja": "single環境では除外されます。"},
	},
	"6-2_ClickHouse_version": {
		"run": {"ko": "Clickhouse의 버전을 확인합니다.", "en": "Check the version of ClickHouse.", "ja": "ClickHouseのバージョンを確認します。"},
		"skip": {"ko": "single 환경에서는 제외됩니다.", "en": "Excluded in single server environment.", "ja": "single環境では除外されます。"},
	},
	"6-3_ClickHouse_engine": {
		"run": {"ko": "Clickhouse의 엔진을 확인합니다.", "en": "Check the engine of ClickHouse.", "ja": "ClickHouseのエンジンを確認します。"},
		"skip": {"ko": "single 환경에서는 제외됩니다.", "en": "Excluded in single server environment.", "ja": "single環境では除外されます。"},
	},
	"6-4_ClickHouse_max_thread": {
		"run": {"ko": "Clickhouse의 Max Threads를 조회합니다.", "en": "Check the Max Threads of ClickHouse.", "ja": "ClickHouseのMax Threadsを確認します。"},
		"skip": {"ko": "single 환경에서는 제외됩니다.", "en": "Excluded in single server environment.", "ja": "single環境では除外されます。"},
	},
	"6-5_ClickHouse_cpu_limit": {
		"run": {"ko": "Clickhouse의 CPU 제한 상태를 조회합니다.", "en": "Check the CPU limit status of ClickHouse.", "ja": "ClickHouseのCPU制限状態を確認します。"},
		"skip": {"ko": "single 환경에서는 제외됩니다.", "en": "Excluded in single server environment.", "ja": "single環境では除外されます。"},
	},
	"6-6_ClickHouse_cluster_size": {
		"run": {"ko": "Clickhouse의 cluster를 조회합니다.", "en": "Check the cluster of ClickHouse.", "ja": "ClickHouseのクラスタを確認します。"},
	},
	"6-6_ClikckHouse_cluster_size": {
		"skip": {"ko": "single 환경에서는 제외됩니다.", "en": "Excluded in single server environment.", "ja": "single環境では除外されます。"},
	},
	"6-7_ClickHouse_db_list": {
		"run": {"ko": "Clickhouse의 DB를 조회합니다.", "en": "Check the databases of ClickHouse.", "ja": "ClickHouseのDBを確認します。"},
		"skip": {"ko": "single 환경에서는 제외됩니다.", "en": "Excluded in single server environment.", "ja": "single環境では除外されます。"},
	},
	"6-8_ClickHouse_table_list": {
		"run": {"ko": "Clickhouse의 liz table을 조회합니다.", "en": "Check the liz tables of ClickHouse.", "ja": "ClickHouseのlizテーブルを確認します。"},
		"skip": {"ko": "single 환경에서는 제외됩니다.", "en": "Excluded in single server environment.", "ja": "single環境では除外されます。"},
	},
	"6-9_ClickHouse_Daily_Data_Size": {
		"run": {"ko": "checkvalue table에서 일자별 데이터를 조회합니다.(대략적인 개수입니다.)", "en": "Check daily data in the checkvalue table. (Approximate count.)", "ja": "checkvalueテーブルの日別データを確認します。（概算です。）"},
		"skip": {"ko": "single 환경에서는 제외됩니다.", "en": "Excluded in single server environment.", "ja": "single環境では除外されます。"},
	},
	"6-10_ClickHouse_Total_Data_Size": {
		"run": {"ko": "checkvalue table에서 조회된 일자별 데이터의 총 합을 구합니다.(대략적인 개수입니다.)", "en": "Check the total sum of daily data retrieved from the checkvalue table. (Approximate count.)", "ja": "checkvalueテーブルから取得した日別データの合計を確認します。（概算です。）"},
		"skip": {"ko": "single 환경에서는 제외됩니다.", "en": "Excluded in single server environment.", "ja": "single環境では除外されます。"},
	},
	"6-11_ClickHouse_Today_Total_Count": {
		"run": {"ko": "금일 전체 관제점 수집 개수를 구합니다.(대략적인 개수입니다.)", "en": "Check the total number of checkpoints collected this today. (Approximate count.)", "ja": "本日の全監視ポイントの収集件数を算出します（概算です）。"},
		"skip": {"ko": "single 환경에서는 제외됩니다.", "en": "Excluded in single server environment.", "ja": "single環境では除外されます。"},
	},
	"6-12_ClickHouse_Monthly_Total_Count": {
		"run": {"ko": "이번 달 전체 관제점 수집 개수를 구합니다.(대략적인 개수입니다.)", "en": "Check the total number of checkpoints collected this month. (Approximate count.)", "ja": "今月の全体の観測点収集数を確認します。（概算です。）"},
		"skip": {"ko": "single 환경에서는 제외됩니다.", "en": "Excluded in single server environment.", "ja": "single環境では除外されます。"},
	},
	"6-13_ClickHouse_Daily_Avg_Count": {
		"run": {"ko": "이번 달 일 평균 수집 개수를 구합니다.(대략적인 개수입니다.)", "en": "Check the daily average number of checkpoints collected this month. (Approximate count.)", "ja": "今月の日別平均収集数を確認します。（概算です。）"},
		"skip": {"ko": "single 환경에서는 제외됩니다.", "en": "Excluded in single server environment.", "ja": "single環境では除外されます。"},
	},
	"6-14_Clickhouse_DIR_size_check": {
		"run": {"ko": "클릭하우스의 디렉토리 용량을 계산합니다.", "en": "Calculate ClickHouse directory usage and display data size per partition.", "ja": "ClickHouse のディレクトリ容量を計算します。パーティションごとのデータサイズを表示します。"},
		"skip": {"ko": "single 환경에서는 제외됩니다.", "en": "Excluded in single server environment.", "ja": "single環境では除外されます。"},
	},
	"7-1_Redis_Version": {
		"run": {"ko": "Redis의 버전을 확인합니다.", "en": "Check the version of Redis.", "ja": "Redisのバージョンを確認します。"},
	},
	"7-2_Redis_status": {
		"run": {"ko": "Redis의 활성화 상태 및 포트 5000 리스닝 여부를 확인합니다.", "en": "Check the activation status of Redis and whether port 5000 is listening.", "ja": "Redisのアクティブ状態およびポート5000のリスニング状況を確認します。"},
	},
	"7-3_Redis_Role": {
		"run": {"ko": "Redis Role를 확인합니다.", "en": "Check the role of Redis.", "ja": "RedisのRoleを確認します。"},
	},
	"7-4_Redis_Info": {
		"run": {"ko": "Redis Info를 확인합니다.", "en": "Check the info of Redis.", "ja": "Redisのinfoを確認します。"},
	},
	"8-1_Redis_Sentinel_Version": {
		"run": {"ko": "Redis-Sentinel의 버전을 확인합니다.", "en": "Check the version of Redis-Sentinel.", "ja": "Redis-Sentinelのバージョンを確認します。"},
	},
	"8-2_Redis_Sentinel_status": {
		"run": {"ko": "Redis-Sentinel의 활성화 상태 및 포트 26379 리스닝 여부를 확인합니다.", "en": "Check the activation status of Redis-Sentinel and whether port 26379 is listening.", "ja": "Redis-Sentinelのアクティブ状態およびポート26379のリスニング状況を確認します。"},
	},
	"8-3_Redis_Sentinel_Role": {
		"run": {"ko": "Redis-Sentinel의 Role를 확인합니다.", "en": "Check the role of Redis-Sentinel.", "ja": "Redis-SentinelのRoleを確認します。"},
	},
	"8-4_Redis_Sentinel_Info": {
		"run": {"ko": "Redis-Sentinel의 info를 확인합니다.", "en": "Check the info of Redis-Sentinel.", "ja": "Redis-Sentinelのinfoを確認します。"},
	},
}

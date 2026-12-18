import { useEffect, useRef, useState } from "react";
import { EventsOn } from "../wailsjs/runtime";
import {
  ListHosts, Connect, Disconnect, DeleteHost, SetInterval,
  ConnectMany, DisconnectMany, SaveHosts,
  StatsDeleteClusterConnection,
  StartRecording, StopRecording,
  NethogsInstall, NethogsRollback,
  OpenLogDialog, LogFrameAt,
  KillProcess,
  ServiceAction,
  PwConfig, RenewPasswords,
  AutoUpdate, ApplyUpdate, GetPendingReleaseNotes, MarkReleaseNotesSeen,
  UpdateInstallSupported,
  ChooseCaptureSavePath, DownloadCapture, CancelCaptureDownload,
  ChooseLogCollectFolder, CollectLogs, CancelLogCollect,
  OpenLogCollectFolder, BundleLogCollect, RedownloadLogCollect,
} from "../wailsjs/go/main/App";

const REFRESH_OPTS = [1, 2, 3, 5, 10, 15, 20, 30, 60];
import { host, main, monitor, updater } from "../wailsjs/go/models";
import { Frame, HostStatus, Capabilities, SortKey, SortSpec, MAX_SORT, SysSample } from "./types";
import ProcTable from "./components/ProcTable";
import PerformanceView from "./components/PerformanceView";
import DetailModal from "./components/DetailModal";
import ConnectDialog from "./components/ConnectDialog";
import ClusterDialog from "./components/ClusterDialog";
import StatsRegistration from "./components/StatsRegistration";
import ClusterPasswordDialog from "./components/ClusterPasswordDialog";
import ClusterOverview from "./components/ClusterOverview";
import { LogCollectProgress, LogCollectTaskReq } from "./components/LogCollectView";
import ContextMenu from "./components/ContextMenu";
import ConfirmDialog from "./components/ConfirmDialog";
import PlaybackBar from "./components/PlaybackBar";
import ScheduledModal from "./components/ScheduledModal";
import PacketCaptureModal from "./components/PacketCaptureModal";
import PasswordDialog from "./components/PasswordDialog";
import { fmtUptime, fmtClock } from "./format";
import { newUUID } from "./uuid";
import { PwInfo, isUrgent, pwTooltip, expLabel } from "./pw";

interface Playback {
  meta: main.LogMeta;
  hostId: string;
  count: number;        // total frames for this host (from meta)
  index: number;
  frame: Frame | null;  // current frame, loaded on demand (never hold them all)
  playing: boolean;
}

// Frame count for a host from the log meta.
const hostFrameCount = (meta: main.LogMeta, hostId: string) =>
  meta.hosts?.find((h) => h.id === hostId)?.frames ?? 0;

const basename = (p: string) => p.split(/[\\/]/).pop() || p;
import "./taskmgr.css";

// Module-level guard so the silent startup auto-update runs exactly once even
// if React StrictMode double-invokes the mount effect in dev.
let autoApplyFired = false;

// If the app is still alive this long after "installing…" was shown, quitting
// was blocked (the installer waits 30 s, then gives up without changing
// anything) — the backend allows another try after the same 45 s.
const INSTALL_STUCK_MS = 45_000;
const INSTALL_STUCK_NOTE = "업데이트가 끝나지 않았어요. 다시 눌러 주세요";

export default function App() {
  const [hosts, setHosts] = useState<host.Host[]>([]);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [frames, setFrames] = useState<Record<string, Frame>>({});
  const [status, setStatus] = useState<Record<string, HostStatus>>({});
  const [caps, setCaps] = useState<Record<string, Capabilities>>({});
  const [nethogs, setNethogs] = useState<Record<string, { active: boolean; installedByUs: boolean }>>({});
  const [nhBusy, setNhBusy] = useState<Record<string, boolean>>({});

  const [search, setSearch] = useState("");
  const [hideKthreads, setHideKthreads] = useState(false);
  const [topLevelOnly, setTopLevelOnly] = useState(false);
  const [view, setView] = useState<"proc" | "perf">("proc");
  const [sysHist, setSysHist] = useState<Record<string, SysSample[]>>({});
  const [theme, setTheme] = useState<"dark" | "light">(
    () => (localStorage.getItem("theme") === "light" ? "light" : "dark")
  );
  useEffect(() => {
    document.documentElement.classList.toggle("light", theme === "light");
    try { localStorage.setItem("theme", theme); } catch { /* ignore */ }
  }, [theme]);
  // Empty = the implicit default (CPU descending), which is always the lowest-
  // priority tiebreaker. Explicit sorts layer ON TOP of it, so clicking any
  // column visibly reorders while CPU-desc still breaks ties.
  const [sort, setSort] = useState<SortSpec[]>([]);
  const [selectedPid, setSelectedPid] = useState<number | null>(null);
  const [detailPid, setDetailPid] = useState<number | null>(null);
  const [playback, setPlayback] = useState<Playback | null>(null);

  const [dialog, setDialog] = useState<{ open: boolean; editing?: host.Host }>({ open: false });
  const [clusterDialogOpen, setClusterDialogOpen] = useState(false);
  const [statsOpen, setStatsOpen] = useState(false);
  // The cluster the registration was opened for (its saved connection is used).
  const [statsCluster, setStatsCluster] = useState<{ id: string; name: string; addr: string } | null>(null);
  const [clusterEdit, setClusterEdit] = useState<{ id: string; name: string; hosts: host.Host[] } | null>(null);
  const [clusterPwDialog, setClusterPwDialog] = useState<{ id: string; name: string } | null>(null);
  const [ctx, setCtx] = useState<{ x: number; y: number; h: host.Host } | null>(null);
  const [clusterCtx, setClusterCtx] = useState<{ x: number; y: number; id: string; name: string } | null>(null);
  // Right-click-on-process menu and the terminate confirmation it opens. hostId
  // is pinned to the row that was clicked (single-host OR a cluster column), so
  // the kill never resolves the target from whatever happens to be "selected".
  const [procCtx, setProcCtx] = useState<{ x: number; y: number; pid: number; name: string; hostId: string; service: string } | null>(null);
  const [killConfirm, setKillConfirm] = useState<{ pid: number; name: string; force: boolean; hostId: string } | null>(null);
  const [svcConfirm, setSvcConfirm] = useState<{ unit: string; name: string; action: "stop" | "restart"; hostId: string } | null>(null);
  // When set, the main area shows the cluster overview dashboard instead of a
  // single host. Selecting a host (row or overview card) clears it.
  const [overviewClusterId, setOverviewClusterId] = useState<string | null>(null);
  const [collapsed, setCollapsed] = useState<Record<string, boolean>>(() => {
    try { return JSON.parse(localStorage.getItem("rtm.collapsed") || "{}"); } catch { return {}; }
  });
  function toggleCollapse(cid: string) {
    setCollapsed((prev) => {
      const next = { ...prev, [cid]: !prev[cid] };
      try { localStorage.setItem("rtm.collapsed", JSON.stringify(next)); } catch { /* ignore */ }
      return next;
    });
  }
  const [recording, setRecording] = useState<{ active: boolean; hostId: string; path: string }>(
    { active: false, hostId: "", path: "" }
  );
  const [schedOpen, setSchedOpen] = useState(false);
  // Packet capture. capState is per host so the toolbar and the cluster cards can
  // show "capturing" without asking the server; it is fed by the "capture" event
  // the session watcher emits (including a snapshot right after connect, which is
  // what restores this after an app restart).
  const [pcapOpen, setPcapOpen] = useState(false);
  const [capState, setCapState] = useState<Record<string, { running: number; undownloaded: number }>>({});
  // An in-flight capture download. It lives here rather than in the modal so an
  // 8GB transfer keeps reporting while the operator closes the dialog and goes
  // back to monitoring.
  const [pcapDl, setPcapDl] = useState<{ hostId: string; id: string; copied: number; total: number; pct: number } | null>(null);
  // Bulk log collection. The run outlives the view: several servers copying,
  // compressing and transferring gigabytes takes minutes, and the operator has to
  // be able to switch back to the process list while it happens.
  const [lcRunning, setLcRunning] = useState(false);
  const [lcProgress, setLcProgress] = useState<Record<string, LogCollectProgress>>({});
  const [lcCancelling, setLcCancelling] = useState(false);
  const [lcResult, setLcResult] = useState<main.LogCollectResult | null>(null);
  // Managed-account (liz/root) password expiry, keyed by host id. Seeded from the
  // persisted host cache and refreshed live via the "pwstatus" event on connect.
  const [pwStatus, setPwStatus] = useState<Record<string, PwInfo>>({});
  const [pwWarnDays, setPwWarnDays] = useState(10);
  const [pwDismissed, setPwDismissed] = useState<Set<string>>(new Set());
  const [pwAlert, setPwAlert] = useState<{ hostId: string; name: string } | null>(null);
  const [pwDialog, setPwDialog] = useState<{ hostId: string; name: string } | null>(null);
  const [refreshSec, setRefreshSec] = useState<number>(
    () => Number(localStorage.getItem("rtm.interval")) || 10
  );
  const [toast, setToast] = useState("");

  // Auto-updater UI: a manual "update now" button (shown when a newer build was
  // not auto-installed — Linux/macOS, or a failed/skipped install on Windows), a
  // sticky "installing…" message while the app hands off to the new exe, and a
  // one-shot release-notes popup carried over from a version that just updated.
  const [manualUpdate, setManualUpdate] = useState<updater.UpdateInfo | null>(null);
  const [updateReason, setUpdateReason] = useState(""); // why it was not auto-installed
  const [canInstall, setCanInstall] = useState(false); // Windows: installs in-app; else opens the release page
  const [updateMsg, setUpdateMsg] = useState(""); // sticky "installing…" (the app quits shortly)
  const [updateStuck, setUpdateStuck] = useState(false); // last install did not finish → button says so
  const installTimer = useRef<number | undefined>(undefined);
  // Sticky "installing…" message: the app quits in a moment. If it is still
  // alive after INSTALL_STUCK_MS, quitting was blocked and nothing was
  // installed — drop the message and bring the manual button back.
  const showInstalling = (info: updater.UpdateInfo) => {
    setUpdateMsg("새 버전 " + (info?.latestVersion ?? "") + " 설치 중… 잠시 후 다시 켜집니다");
    window.clearTimeout(installTimer.current);
    const giveUp = () => {
      window.clearTimeout(installTimer.current);
      offCancelled();
      setUpdateMsg("");
      setManualUpdate(info);
      setUpdateStuck(true);
    };
    // The backend stays open (and emits this) when the installer died before
    // this app quit; otherwise the timer covers a quit that was blocked.
    const offCancelled = EventsOn("update:cancelled", giveUp);
    installTimer.current = window.setTimeout(giveUp, INSTALL_STUCK_MS);
  };
  const [releaseNotes, setReleaseNotes] = useState<{ version: string; notes: string } | null>(null);

  // The event listeners are registered once, so they cannot close over `hosts`.
  // This ref carries the id → display-name map into them.
  const hostNameRef = useRef<Record<string, string>>({});
  useEffect(() => {
    const m: Record<string, string> = {};
    for (const h of hosts) m[h.id] = h.name || h.addr || h.id;
    hostNameRef.current = m;
  }, [hosts]);

  const toastTimer = useRef<number | null>(null);
  const showToast = (m: string) => {
    setToast(m);
    if (toastTimer.current) window.clearTimeout(toastTimer.current);
    toastTimer.current = window.setTimeout(() => setToast(""), 3000);
  };

  const refreshHosts = async () => {
    const h = await ListHosts().catch(() => [] as host.Host[]);
    setHosts(h ?? []);
    // Seed the expiry cache from each host's persisted last-known values so the
    // hover tooltip works before (re)connecting. Live "pwstatus" events override.
    setPwStatus((prev) => {
      const next = { ...prev };
      for (const x of h ?? []) {
        const liz = (x as any).lizExpDays ?? 0;
        const root = (x as any).rootExpDays ?? 0;
        if (!next[x.id] && (liz !== 0 || root !== 0)) {
          next[x.id] = { hasLiz: liz !== 0, hasRoot: root !== 0, lizExpDays: liz, rootExpDays: root };
        }
      }
      return next;
    });
    return h ?? [];
  };

  // Terminate a process on an explicit host (pinned by the row that was
  // right-clicked). Only reachable through the confirmation dialog. Before
  // signalling, re-check the host's latest frame: if the PID vanished or now
  // carries a different name, the row is stale — refuse rather than risk hitting
  // a recycled PID. (The exit→reuse race within the SSH round-trip is inherent
  // to any kill-by-PID tool and can't be fully closed; this catches the common
  // "already exited / changed" case.)
  async function doKill(t: { hostId: string; pid: number; name: string; force: boolean }) {
    if (!t.hostId) return;
    const live = frames[t.hostId]?.procs.find((p) => p.pid === t.pid);
    if (!live) {
      showToast(`PID ${t.pid} 프로세스가 이미 종료되었거나 목록에 없습니다`);
      return;
    }
    if (live.name !== t.name) {
      showToast(`PID ${t.pid}가 다른 프로세스로 바뀌었습니다 (${t.name} → ${live.name}). 다시 시도하세요`);
      return;
    }
    try {
      await KillProcess(t.hostId, t.pid, t.force);
      showToast(`PID ${t.pid} (${t.name}) ${t.force ? "강제 종료(SIGKILL)" : "종료(SIGTERM)"} 신호를 보냈습니다`);
    } catch (e: any) {
      showToast(typeof e === "string" ? e : e?.message ?? "프로세스 종료 실패");
    }
  }

  async function doService(t: { hostId: string; unit: string; name: string; action: "stop" | "restart" }) {
    if (!t.hostId || !t.unit) return;
    try {
      await ServiceAction(t.hostId, t.unit, t.action);
      showToast(`${t.unit} ${t.action === "restart" ? "재시작" : "정지"} 완료`);
    } catch (e: any) {
      showToast(typeof e === "string" ? e : e?.message ?? "서비스 동작 실패");
    }
  }

  useEffect(() => { void refreshHosts(); }, []);
  useEffect(() => { PwConfig().then((c) => setPwWarnDays(c.expiryWarnDays || 10)).catch(() => {}); }, []);

  // ---- Auto-update (silent startup path, run once) ----
  useEffect(() => {
    if (autoApplyFired) return;
    autoApplyFired = true;
    (async () => {
      // Pop the release notes stashed by the version that just updated (once).
      try {
        const notes = await GetPendingReleaseNotes();
        if (notes?.version) setReleaseNotes({ version: notes.version, notes: notes.notes ?? "" });
      } catch { /* ignore */ }
      // Startup update: if a newer build exists the backend downloads it,
      // verifies it and hands off to the new exe (applying=true → this app quits
      // in a moment). If it could not auto-install (Linux/macOS, or a failed
      // install), show the manual button (blocked=true, reason in the tooltip).
      try { setCanInstall(await UpdateInstallSupported()); } catch { /* ignore */ }
      try {
        const r = await AutoUpdate();
        if (r?.applying) {
          showInstalling(r.info);
        } else if (r?.info?.available) {
          setManualUpdate(r.info);
          setUpdateReason(r.reason ?? "");
        }
      } catch { /* ignore */ }
    })();
  }, []);

  const dismissReleaseNotes = () => {
    setReleaseNotes(null);
    MarkReleaseNotesSeen().catch(() => {});
  };

  const applyManualUpdate = async () => {
    if (!manualUpdate) return;
    setUpdateStuck(false);
    if (canInstall) showInstalling(manualUpdate);
    else showToast("브라우저에서 다운로드 페이지를 엽니다… " + (manualUpdate.latestVersion ?? ""));
    try {
      // Windows: installs and quits; on failure opens the release page and
      // returns the reason. Linux/macOS: opens the release page.
      await ApplyUpdate(manualUpdate);
    } catch (e: any) {
      window.clearTimeout(installTimer.current);
      setUpdateMsg("");
      showToast(typeof e === "string" ? e : e?.message ?? "업데이트 실패");
    }
  };

  // ---- backend events ----
  useEffect(() => {
    const offFrame = EventsOn("frame", (f: Frame) => {
      setFrames((prev) => ({ ...prev, [f.hostId]: f }));
      // Accumulate a rolling system-metrics history (no per-process rows) for the
      // performance charts. ~120 samples (2 min at 1s).
      setSysHist((prev) => {
        const arr = (prev[f.hostId] ?? []).slice(-119);
        arr.push({
          t: f.t, cpu: f.cpu, mem: f.mem, memTotal: f.memTotal, memUsed: f.memUsed,
          swapTotal: f.swapTotal, swapUsed: f.swapUsed,
          netRx: f.netRx, netTx: f.netTx, netSpeed: f.netSpeed,
          nets: f.nets, disks: f.disks,
        });
        return { ...prev, [f.hostId]: arr };
      });
    });
    const offStatus = EventsOn("status", (s: any) => {
      setStatus((prev) => ({ ...prev, [s.hostId]: { state: s.state, detail: s.detail } }));
      // Drop the capture state on disconnect. Without this the toolbar and the
      // cluster card would keep showing "capturing" for a host we can no longer
      // see — the capture may well still be running, but we cannot claim to know.
      if (s.state === "stopped" || s.state === "error") {
        setCapState((prev) => {
          if (!prev[s.hostId]) return prev;
          const next = { ...prev };
          delete next[s.hostId];
          return next;
        });
      }
    });
    const offNet = EventsOn("nethogs", (s: any) => {
      setNethogs((prev) => ({
        ...prev,
        [s.hostId]: { active: s.active, installedByUs: s.installedByUs },
      }));
      if (s.msg) showToast(s.msg);
    });
    const offPw = EventsOn("pwstatus", (s: any) => {
      setPwStatus((prev) => ({
        ...prev,
        [s.hostId]: {
          hasLiz: !!s.hasLiz, hasRoot: !!s.hasRoot,
          lizExpDays: s.lizExpDays ?? 0, rootExpDays: s.rootExpDays ?? 0,
          todayDays: s.todayDays, err: s.err,
        },
      }));
    });
    const offRec = EventsOn("recording", (s: any) => {
      setRecording({ active: s.active, hostId: s.hostId || "", path: s.path || "" });
      if (s.auto) showToast("연결이 끊겨 실시간 기록을 자동 중지했습니다");
      else if (s.active) showToast(`기록 시작 — ${s.path}`);
      else if (s.path) showToast(`기록 종료 — ${s.path}`);
    });
    // Packet-capture transitions. "snapshot" arrives right after connect so the
    // toolbar recovers a capture that was started before this app was launched;
    // the rest are real transitions, including the self-stops (deadline, size cap,
    // low disk) that the operator is not sitting in front of the modal for.
    const offCap = EventsOn("capture", (s: any) => {
      if (!s?.hostId) return;
      setCapState((prev) => ({
        ...prev,
        [s.hostId]: { running: s.running ?? 0, undownloaded: s.undownloaded ?? 0 },
      }));
      if (s.state === "snapshot" || s.state === "deleted") return;
      const name = hostNameRef.current[s.hostId] ?? s.hostId;
      if (s.state === "started") showToast(`${name}: 패킷 캡쳐 시작`);
      else if (s.state === "stopping") showToast(`${name}: 패킷 캡쳐 중지 중…`);
      else if (s.state === "failed") showToast(`${name}: 패킷 캡쳐 실행 실패 — ${s.msg || ""}`);
      else showToast(`${name}: 패킷 캡쳐 종료 — ${s.msg || s.status || ""}`);
    });
    const offDl = EventsOn("pcapDl", (s: any) => {
      if (!s?.hostId) return;
      if (s.done) {
        setPcapDl(null);
        return;
      }
      setPcapDl({
        hostId: s.hostId, id: s.id, copied: s.copied ?? 0,
        total: s.total ?? 0, pct: s.pct ?? 0,
      });
    });
    // Per-server collection progress. Keyed by host so several servers can be in
    // different stages at once — which they will be, since they run concurrently.
    const offLc = EventsOn("logCollect", (s: any) => {
      if (!s?.hostId) return;
      setLcProgress((prev) => ({
        ...prev,
        [s.hostId]: {
          stage: s.stage || "", done: s.done ?? 0, total: s.total ?? 0,
          pct: s.pct ?? 0, err: s.err || "", canceled: !!s.canceled,
        },
      }));
    });
    return () => { offFrame(); offStatus(); offNet(); offPw(); offRec(); offCap(); offDl(); offLc(); };
  }, []);

  // Raise the expiry alert for the first urgent, not-yet-dismissed host. One at a
  // time; acting on it (Y/N) dismisses that host so the next can surface.
  useEffect(() => {
    if (pwAlert) return;
    for (const h of hosts) {
      const info = pwStatus[h.id];
      if (info && !pwDismissed.has(h.id) && isUrgent(info, pwWarnDays)) {
        setPwAlert({ hostId: h.id, name: h.name });
        break;
      }
    }
  }, [pwStatus, hosts, pwWarnDays, pwDismissed, pwAlert]);

  // ---- 로그 수집 ----------------------------------------------------------
  // The folder is asked for first, as its own step: bundled into the collection the
  // UI would sit at "0%" for as long as the operator takes to browse.
  async function startLogCollect(tasks: LogCollectTaskReq[]) {
    if (tasks.length === 0 || lcRunning) return;
    let dir = "";
    try { dir = await ChooseLogCollectFolder(); } catch { return; }
    if (!dir) return;
    setLcProgress({});
    setLcResult(null);
    setLcCancelling(false);
    setLcRunning(true);
    try {
      const res = await CollectLogs(
        tasks.map((t) => ({
          hostId: t.hostId,
          req: {
            picks: t.picks, fromMs: t.fromMs, toMs: t.toMs, recentDays: t.recentDays,
            target: t.target, serverDir: t.serverDir, hostName: "", addr: "", tz: "",
            journalUnits: t.journalUnits, journalMaxBytes: 0,
          },
        })) as any,
        dir
      );
      setLcResult(res);
      const failed = res?.failed ?? 0;
      const canceled = res?.canceled ?? 0;
      showToast(failed + canceled > 0
        ? `로그 수집 — 성공 ${res.ok}대` + (canceled > 0 ? `, 취소 ${canceled}대` : "")
          + (failed > 0 ? `, 실패 ${failed}대` : "") + ` (${res.dir})`
        : `로그 수집 완료 — ${res.ok}대 (${res.dir})`);
    } catch (e: any) {
      showToast(`로그 수집 실패 — ${String(e?.message ?? e)}`);
    } finally {
      setLcRunning(false);
      setLcCancelling(false);
    }
  }

  // Re-fetch an archive a previous run left on a host. The folder is asked for
  // separately, as with a fresh collection.
  async function redownloadLogCollect(hostId: string, path: string) {
    if (lcRunning) return;
    let dir = "";
    try { dir = await ChooseLogCollectFolder(); } catch { return; }
    if (!dir) return;
    setLcRunning(true);
    try {
      const r = await RedownloadLogCollect(hostId, path, dir);
      showToast(r.cleaned
        ? `다시 내려받았습니다 — ${r.files}개 (${r.path}) · 서버 정리 완료`
        : `다시 내려받았습니다 — ${r.path} (서버에 아직 남아 있습니다)`);
    } catch (e: any) {
      showToast(`다시 내려받기 실패 — ${String(e?.message ?? e)}`);
    } finally {
      setLcRunning(false);
    }
  }

  async function bundleLogCollect() {
    if (!lcResult?.dir) return;
    try {
      showToast(`하나로 묶는 중… — ${await BundleLogCollect(lcResult.dir)}`);
    } catch (e: any) {
      showToast(`묶기 실패 — ${String(e?.message ?? e)}`);
    }
  }

  const dismissPw = (hostId: string) =>
    setPwDismissed((prev) => { const n = new Set(prev); n.add(hostId); return n; });

  async function alertRenew(hostId: string, name: string) {
    showToast(`${name}: 패스워드 만료일 갱신 중… (창을 닫지 마세요)`);
    try {
      await RenewPasswords(hostId);
      showToast(`${name}: 패스워드 만료일 갱신 완료`);
    } catch (e: any) {
      const msg = typeof e === "string" ? e : e?.message ?? "갱신 실패";
      showToast(`${name}: 갱신 실패 — ${msg}. 🔑 패스워드 관리에서 이력을 확인하세요`);
    }
  }

  // ---- Ctrl+S toggles immediate recording for the selected host ----
  // Ignored while a modal owns the keyboard: Ctrl+S inside the capture or
  // connection dialog would otherwise pop a native Save As behind it.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "s") {
        e.preventDefault();
        if (schedOpen || pcapOpen || dialog.open || clusterDialogOpen || !!pwDialog) return;
        void toggleRecord();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  });

  // ---- capture download (owned here so it outlives the modal) ----
  async function downloadCapture(hostId: string, cm: monitor.CapMeta) {
    if (pcapDl) {
      showToast("이미 다운로드가 진행 중입니다");
      return;
    }
    const live = cm.status === "running" || cm.status === "stopping";
    try {
      // The Save As dialog is a separate call: bundled with the transfer, the UI
      // would sit at "0%" for as long as the operator takes to pick a folder.
      const path = await ChooseCaptureSavePath(hostId, cm.id, cm.iface || "any", live);
      if (!path) return;
      setPcapDl({ hostId, id: cm.id, copied: 0, total: cm.sizeBytes, pct: 0 });
      await DownloadCapture(hostId, cm.id, path);
      showToast(`패킷 캡쳐 저장 완료 — ${basename(path)}`);
    } catch (e: any) {
      showToast(`다운로드 실패: ${typeof e === "string" ? e : e?.message ?? e}`);
    } finally {
      setPcapDl(null);
    }
  }

  async function toggleRecord() {
    try {
      if (recording.active) {
        await StopRecording();
        return;
      }
      if (!selectedId) {
        showToast("기록할 호스트를 먼저 선택하세요");
        return;
      }
      await StartRecording(selectedId); // opens native Save As; emits "recording"
    } catch (err: any) {
      showToast(`기록 실패: ${err}`);
    }
  }

  // ---- log playback ----
  async function openLog() {
    try {
      const meta = await OpenLogDialog();
      if (!meta || !meta.hosts || meta.hosts.length === 0) return;
      const hostId = meta.hosts[0].id;
      setDetailPid(null);
      setPlayback({ meta, hostId, count: hostFrameCount(meta, hostId), index: 0, frame: null, playing: false });
    } catch (e: any) {
      showToast(`로그 열기 실패: ${e}`);
    }
  }

  function selectLogHost(hostId: string) {
    setPlayback((p) =>
      p ? { ...p, hostId, count: hostFrameCount(p.meta, hostId), index: 0, frame: null, playing: false } : p
    );
  }

  // Load the current frame on demand whenever the host or index changes. Frames
  // live in Go memory; we never copy the whole capture into the renderer (that
  // OOMs the WebView on a busy host). The previous frame stays visible until the
  // new one arrives, so scrubbing/playback don't flash empty.
  useEffect(() => {
    if (!playback) return;
    const { hostId, index } = playback;
    let live = true;
    LogFrameAt(hostId, index)
      .then((f) => {
        if (live) setPlayback((p) => (p && p.hostId === hostId && p.index === index ? { ...p, frame: f } : p));
      })
      .catch(() => {});
    return () => { live = false; };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [playback?.hostId, playback?.index]);

  // advance frames while playing
  useEffect(() => {
    if (!playback?.playing) return;
    const t = window.setInterval(() => {
      setPlayback((p) => {
        if (!p) return p;
        if (p.index >= p.count - 1) return { ...p, playing: false };
        return { ...p, index: p.index + 1 };
      });
    }, 1000);
    return () => window.clearInterval(t);
  }, [playback?.playing]);

  async function handleConnect(id: string) {
    setSelectedId(id);
    setStatus((prev) => ({ ...prev, [id]: { state: "connecting", detail: "" } }));
    try {
      const c = await Connect(id, refreshSec);
      setCaps((prev) => ({ ...prev, [id]: c }));
      if (!c.sudo) {
        showToast("sudo 비밀번호가 일치하지 않아 몇몇 정보는 비활성화됩니다");
      }
    } catch (e: any) {
      showToast(`연결 실패: ${e}`);
    }
  }

  // changeInterval updates the live refresh interval, persists it as the default,
  // and applies it immediately to all connected hosts.
  function changeInterval(sec: number) {
    setRefreshSec(sec);
    try { localStorage.setItem("rtm.interval", String(sec)); } catch {}
    Object.entries(status).forEach(([id, st]) => {
      if (st.state === "streaming") void SetInterval(id, sec);
    });
  }

  function handleDisconnect(id: string) {
    Disconnect(id);
    setFrames((prev) => { const n = { ...prev }; delete n[id]; return n; });
    setSysHist((prev) => { const n = { ...prev }; delete n[id]; return n; });
    setNethogs((prev) => { const n = { ...prev }; delete n[id]; return n; });
  }

  async function handleNethogsInstall(id: string) {
    setNhBusy((prev) => ({ ...prev, [id]: true }));
    try {
      await NethogsInstall(id);
    } catch (e: any) {
      showToast(`네트워크 수집 실패: ${e}`);
    } finally {
      setNhBusy((prev) => ({ ...prev, [id]: false }));
    }
  }

  async function handleNethogsRollback(id: string) {
    setNhBusy((prev) => ({ ...prev, [id]: true }));
    try {
      await NethogsRollback(id);
    } catch (e: any) {
      showToast(`롤백 실패: ${e}`);
    } finally {
      setNhBusy((prev) => ({ ...prev, [id]: false }));
    }
  }

  async function handleSaved(h: host.Host, connect: boolean) {
    setDialog({ open: false });
    await refreshHosts();
    setOverviewClusterId(null);
    setSelectedId(h.id);
    if (connect) void handleConnect(h.id);
  }

  // A standalone host (the old "+ 호스트" way) becomes a one-server cluster
  // named after it, keeping its id, credentials and jump settings.
  async function convertToCluster(h: host.Host) {
    try {
      const cid = newUUID();
      await SaveHosts([host.Host.createFrom({ ...h, clusterId: cid, clusterName: h.name })]);
      await refreshHosts();
      openOverview(cid);
      showToast(`'${h.name}' 을(를) 클러스터로 전환했습니다`);
    } catch (e) {
      showToast(`클러스터 전환 실패: ${e}`);
    }
  }

  async function handleDelete(id: string) {
    const h = hosts.find((x) => x.id === id);
    if (!window.confirm(`호스트 '${h?.name ?? id}' 을(를) 목록에서 삭제할까요?`)) return;
    handleDisconnect(id);
    await DeleteHost(id).catch((e) => showToast(`삭제 실패: ${e}`));
    const list = await refreshHosts();
    if (selectedId === id) setSelectedId(list[0]?.id ?? null);
  }

  // ---- cluster helpers ----
  function selectHost(id: string) {
    setOverviewClusterId(null);
    setSelectedId(id);
  }

  function openStats(cluster: { id: string; name: string; addr: string } | null) {
    setStatsCluster(cluster);
    setStatsOpen(true);
  }

  function openOverview(cid: string) {
    setSelectedId(null);
    setDetailPid(null);
    setOverviewClusterId(cid);
  }

  async function handleClusterSaved(saved: host.Host[], connect: boolean, clusterId?: string) {
    // When editing, delete any members that were removed (dropped from the rows).
    if (clusterEdit) {
      const keep = new Set(saved.map((h) => h.id));
      const removed = clusterEdit.hosts.filter((h) => !keep.has(h.id));
      if (removed.length) {
        disconnectCluster(removed.map((h) => h.id));
        for (const h of removed) await DeleteHost(h.id).catch(() => {});
      }
    }
    setClusterDialogOpen(false);
    setClusterEdit(null);
    await refreshHosts();
    const cid = clusterId ?? ((saved[0] as any)?.clusterId as string | undefined);
    if (cid) openOverview(cid);
    if (connect && saved.length) {
      const ids = saved.map((h) => h.id);
      setStatus((prev) => {
        const n = { ...prev };
        ids.forEach((id) => { n[id] = { state: "connecting", detail: "" }; });
        return n;
      });
      try {
        const res = await ConnectMany(ids, refreshSec);
        setCaps((prev) => {
          const n = { ...prev };
          (res ?? []).forEach((r) => { if (!r.err) n[r.hostId] = r.caps; });
          return n;
        });
        const failed = (res ?? []).filter((r) => r.err);
        if (failed.length) showToast(`${failed.length}대 연결 실패 — 카드에서 개별 재시도`);
      } catch (e: any) {
        showToast(`클러스터 연결 실패: ${e}`);
      }
    }
  }

  async function connectCluster(ids: string[]) {
    if (!ids.length) return;
    setStatus((prev) => {
      const n = { ...prev };
      ids.forEach((id) => { if (n[id]?.state !== "streaming") n[id] = { state: "connecting", detail: "" }; });
      return n;
    });
    try {
      const res = await ConnectMany(ids, refreshSec);
      setCaps((prev) => {
        const n = { ...prev };
        (res ?? []).forEach((r) => { if (!r.err) n[r.hostId] = r.caps; });
        return n;
      });
      const failed = (res ?? []).filter((r) => r.err);
      if (failed.length) showToast(`${failed.length}대 연결 실패`);
    } catch (e: any) {
      showToast(`연결 실패: ${e}`);
    }
  }

  function disconnectCluster(ids: string[]) {
    DisconnectMany(ids);
    ids.forEach((id) => {
      setFrames((prev) => { const n = { ...prev }; delete n[id]; return n; });
      setSysHist((prev) => { const n = { ...prev }; delete n[id]; return n; });
      setNethogs((prev) => { const n = { ...prev }; delete n[id]; return n; });
    });
  }

  async function handleClusterDelete(cid: string, name: string, ids: string[]) {
    if (!window.confirm(`클러스터 '${name}' 의 서버 ${ids.length}대를 모두 삭제할까요?`)) return;
    disconnectCluster(ids);
    for (const id of ids) {
      await DeleteHost(id).catch((e) => showToast(`삭제 실패: ${e}`));
    }
    await StatsDeleteClusterConnection(cid).catch(() => {});
    await refreshHosts();
    if (overviewClusterId === cid) setOverviewClusterId(null);
  }

  // onSort: each click cycles the column through ascending → descending →
  // unsorted. Columns accumulate in click order (first click = highest
  // priority), up to MAX_SORT. When every sort is cleared the table falls back
  // to the default (CPU descending).
  function onSort(k: SortKey) {
    if (!sort.some((s) => s.key === k) && sort.length >= MAX_SORT) {
      showToast(`정렬은 최대 ${MAX_SORT}개까지 가능합니다`);
      return;
    }
    setSort((prev) => {
      const i = prev.findIndex((s) => s.key === k);
      if (i < 0) {
        return [...prev, { key: k, dir: 1 }]; // new column → ascending
      }
      if (prev[i].dir === 1) {
        const n = [...prev]; // ascending → descending
        n[i] = { key: k, dir: -1 };
        return n;
      }
      return prev.filter((_, idx) => idx !== i); // descending → unsorted (drop)
    });
  }

  // Group hosts into named clusters (📦) + standalone. Order preserves ListHosts'
  // name sort; groups appear in first-seen order.
  const clusterGroups: { id: string; name: string; hosts: host.Host[] }[] = [];
  const standalone: host.Host[] = [];
  const groupIndex = new Map<string, number>();
  for (const h of hosts) {
    const cid = (h as any).clusterId as string | undefined;
    if (cid) {
      let idx = groupIndex.get(cid);
      if (idx === undefined) {
        idx = clusterGroups.length;
        groupIndex.set(cid, idx);
        clusterGroups.push({ id: cid, name: (h as any).clusterName || cid, hosts: [] });
      }
      clusterGroups[idx].hosts.push(h);
    } else {
      standalone.push(h);
    }
  }
  const overviewCluster = overviewClusterId
    ? clusterGroups.find((g) => g.id === overviewClusterId) ?? null
    : null;

  const selected = hosts.find((h) => h.id === selectedId) ?? null;
  const frame = selectedId ? frames[selectedId] : undefined;
  // While a process context menu or the terminate confirmation is open, hold the
  // table on a frozen snapshot so live re-sorting can't slide a different row
  // under the cursor between the right-click and pressing "종료" — otherwise the
  // user aims at one process and signals another. doKill still validates against
  // the LIVE frame, so a PID that truly exited/changed is caught regardless.
  const tableFrozen = procCtx !== null || killConfirm !== null || svcConfirm !== null;
  const frozenFrame = useRef<Frame | undefined>(undefined);
  if (!tableFrozen) frozenFrame.current = undefined;
  else if (frozenFrame.current === undefined) frozenFrame.current = frame;
  const tableFrame = tableFrozen ? (frozenFrame.current ?? frame) : frame;
  const st = selectedId ? status[selectedId] : undefined;
  const cap = selectedId ? caps[selectedId] : undefined;
  const connected = st?.state === "streaming" && !!frame;
  const detailProc =
    frame && detailPid != null ? frame.procs.find((p) => p.pid === detailPid) : undefined;
  const selectedClusterId = (selected as any)?.clusterId as string | undefined;

  // Open the process right-click menu via a document-level, capture-phase
  // listener rather than a React onContextMenu on the row. Wails production
  // builds can swallow the row's synthetic contextmenu event (it never reaches
  // React), but a capture-phase document listener fires reliably. We resolve the
  // row from data-pid, so re-sorting between hover and click doesn't matter — the
  // pid is whatever row the cursor is actually over. Live process view only.
  useEffect(() => {
    if (playback || !selected || !frame || view !== "proc") return;
    const hostId = selected.id;
    const onCtx = (e: MouseEvent) => {
      const tr = (e.target as HTMLElement)?.closest?.("tr[data-pid]") as HTMLElement | null;
      if (!tr) return; // right-click off a row → let it bubble and close any open menu
      const pid = Number(tr.dataset.pid);
      if (!Number.isFinite(pid)) return;
      e.preventDefault();
      e.stopPropagation(); // we own this event; don't let ContextMenu's close fire
      const name = tr.dataset.name || String(pid);
      const service = tr.dataset.service || "";
      setSelectedPid(pid);
      setProcCtx({ x: e.clientX, y: e.clientY, pid, name, hostId, service });
    };
    document.addEventListener("contextmenu", onCtx, true);
    return () => document.removeEventListener("contextmenu", onCtx, true);
  }, [playback, selected, frame, view]);

  // Sidebar right-click menus (host / cluster). Bound at the document capture
  // level for the same reason as the process rows — Wails production can swallow
  // a React onContextMenu — so the ⋯ buttons are gone and right-click is the only
  // trigger. Right-clicking empty space matches nothing and bubbles, closing any
  // open menu via ContextMenu's own window listener.
  useEffect(() => {
    const onCtx = (e: MouseEvent) => {
      const el = e.target as HTMLElement | null;
      const hostEl = el?.closest?.("[data-host-id]") as HTMLElement | null;
      if (hostEl) {
        const h = hosts.find((x) => x.id === hostEl.dataset.hostId);
        if (h) {
          e.preventDefault();
          e.stopPropagation();
          setClusterCtx(null);
          setCtx({ x: e.clientX, y: e.clientY, h });
        }
        return;
      }
      const clEl = el?.closest?.("[data-cluster-id]") as HTMLElement | null;
      if (clEl) {
        const cid = clEl.dataset.clusterId!;
        const member = hosts.find((x) => (x as any).clusterId === cid);
        if (member) {
          e.preventDefault();
          e.stopPropagation();
          setCtx(null);
          setClusterCtx({ x: e.clientX, y: e.clientY, id: cid, name: (member as any).clusterName || cid });
        }
      }
    };
    document.addEventListener("contextmenu", onCtx, true);
    return () => document.removeEventListener("contextmenu", onCtx, true);
  }, [hosts]);

  const renderHostItem = (h: host.Host, inCluster: boolean) => {
    const s = status[h.id]?.state;
    const pwUrgent = isUrgent(pwStatus[h.id], pwWarnDays);
    return (
      <div
        key={h.id}
        data-host-id={h.id}
        className={"host-item" + (selectedId === h.id ? " selected" : "") + (inCluster ? " in-cluster" : "")}
        title={pwTooltip(pwStatus[h.id])}
        onClick={() => selectHost(h.id)}
      >
        <div className="host-line1">
          <span className={`dot ${s ?? ""}`} />
          <span className="host-name">{h.name}</span>
          {pwUrgent && <span className="pw-warn-badge" title="패스워드 만료 임박">🔑</span>}
        </div>
        <div className="host-line2">{h.user}@{h.addr}</div>
      </div>
    );
  };

  // ---- playback screen (log reader) ----
  if (playback) {
    const pf = playback.frame;
    const pbDetail =
      pf && detailPid != null ? pf.procs.find((p) => p.pid === detailPid) : undefined;
    return (
      <div className="app">
        <PlaybackBar
          meta={playback.meta}
          hostId={playback.hostId}
          index={playback.index}
          total={playback.count}
          playing={playback.playing}
          currentT={pf?.t ?? 0}
          onHost={selectLogHost}
          onIndex={(i) => setPlayback((p) => (p ? { ...p, index: i, playing: false } : p))}
          onPlayToggle={() => setPlayback((p) => (p ? { ...p, playing: !p.playing } : p))}
          onStep={(d) =>
            setPlayback((p) =>
              p
                ? { ...p, playing: false, index: Math.min(p.count - 1, Math.max(0, p.index + d)) }
                : p
            )
          }
          onClose={() => { setDetailPid(null); setPlayback(null); }}
        />
        <div className="topbar" style={{ borderTop: "1px solid var(--border)" }}>
          <input
            className="search"
            placeholder="이름, 서비스 또는 PID로 검색"
            value={search}
            onChange={(e) => setSearch(e.target.value)}
          />
          <label style={{ display: "flex", alignItems: "center", gap: 4, fontSize: 12, whiteSpace: "nowrap" }}
            title="커널 스레드([대괄호] 프로세스) 숨기기">
            <input type="checkbox" checked={hideKthreads}
              onChange={(e) => setHideKthreads(e.target.checked)} />
            커널 스레드 숨김
          </label>
          <label style={{ display: "flex", alignItems: "center", gap: 4, fontSize: 12, whiteSpace: "nowrap" }}
            title="최상위 프로세스만 (부모 PID ≤ 1, 즉 systemd/커널 직속만)">
            <input type="checkbox" checked={topLevelOnly}
              onChange={(e) => setTopLevelOnly(e.target.checked)} />
            최상위만
          </label>
        </div>
        {pf ? (
          <ProcTable
            frame={pf}
            search={search}
            hideKthreads={hideKthreads}
            topLevelOnly={topLevelOnly}
            sort={sort}
            selectedPid={selectedPid}
            onSort={onSort}
            onSelect={setSelectedPid}
            onOpen={(pid) => setDetailPid(pid)}
          />
        ) : (
          <div className="empty">이 호스트의 프레임이 없습니다</div>
        )}
        {detailPid != null && (
          <DetailModal
            hostId={playback.hostId}
            pid={detailPid}
            current={pbDetail}
            logMode
            onClose={() => setDetailPid(null)}
          />
        )}
        {(updateMsg || toast) && <div className="toast">{updateMsg || toast}</div>}
      </div>
    );
  }

  return (
    <div className="shell">
      {/* ---- sidebar ---- */}
      <aside className="sidebar">
        <div className="sidebar-header">
          <span className="title">호스트</span>
          <div style={{ display: "flex", gap: 4 }}>
            {/* Hosts are added as clusters only, even a single server: log
                collection, memory trend, capacity check and the MK119
                registration live on the cluster view. */}
            <button className="toolbtn primary" onClick={() => setClusterDialogOpen(true)}
              title="서버 1대여도 클러스터로 등록합니다">
              + 클러스터
            </button>
          </div>
        </div>
        <div className="sidebar-sub">RHEL8/9 SSH 대상</div>
        <div className="host-list">
          {hosts.length === 0 ? (
            <div className="sidebar-empty">
              저장된 호스트가 없습니다.<br />“+ 클러스터”로 등록하세요 (서버 1대도 가능).
            </div>
          ) : (
            <>
              {clusterGroups.map((g) => {
                const ids = g.hosts.map((h) => h.id);
                const conn = g.hosts.filter((h) => status[h.id]?.state === "streaming").length;
                const isCollapsed = !!collapsed[g.id];
                const pwUrgentCluster = g.hosts.some((h) => isUrgent(pwStatus[h.id], pwWarnDays));
                const clusterPwTip = "패스워드 만료\n" + g.hosts.map((h) => {
                  const info = pwStatus[h.id];
                  const liz = info?.hasLiz ? expLabel(info.lizExpDays) : "-";
                  const root = info?.hasRoot ? expLabel(info.rootExpDays) : "-";
                  return `  ${h.name}: liz ${liz} / root ${root}`;
                }).join("\n");
                return (
                  <div key={g.id} className="cluster-group">
                    <div
                      data-cluster-id={g.id}
                      className={"cluster-head" + (overviewClusterId === g.id ? " selected" : "")}
                      title={clusterPwTip}
                      onClick={() => openOverview(g.id)}
                    >
                      <span
                        className="caret"
                        onClick={(e) => { e.stopPropagation(); toggleCollapse(g.id); }}
                        title={isCollapsed ? "펼치기" : "접기"}
                      >
                        {isCollapsed ? "▸" : "▾"}
                      </span>
                      <span className="cluster-icon">📦</span>
                      <span className="host-name">{g.name}</span>
                      {pwUrgentCluster && <span className="pw-warn-badge" title="패스워드 만료 임박">🔑</span>}
                      <span className="cluster-count">{conn}/{g.hosts.length}</span>
                    </div>
                    {!isCollapsed && g.hosts.map((h) => renderHostItem(h, true))}
                  </div>
                );
              })}
              {standalone.length > 0 && (
                <>
                  <div className="host-group-sep" title="개별 호스트 등록은 더 이상 지원하지 않습니다. 우클릭 → 클러스터로 전환">개별 호스트 (우클릭 → 클러스터로 전환)</div>
                  {standalone.map((h) => renderHostItem(h, false))}
                </>
              )}
            </>
          )}
        </div>
        <div className="sidebar-footer">
          <button className="toolbtn" style={{ width: "100%", marginBottom: 6 }} onClick={() => {
            // The cluster on screen: the overview, or the selected host's cluster.
            const cid = overviewClusterId ?? ((selected as any)?.clusterId as string | undefined);
            const g = cid ? clusterGroups.find((x) => x.id === cid) : undefined;
            openStats(g ? { id: g.id, name: g.name, addr: g.hosts[0]?.addr ?? "" } : null);
          }}>MK119 리소스 수집 등록</button>
          {manualUpdate && (
            <button className="toolbtn"
              style={{
                width: "100%", marginBottom: 6,
                background: "#2f6f3f", borderColor: "#3c9553", color: "#fff",
              }}
              onClick={applyManualUpdate}
              disabled={!!updateMsg}
              title={canInstall
                ? (updateReason ? updateReason + "\n" : "") + "누르면 새 버전을 내려받아 설치하고 다시 켭니다"
                : "브라우저에서 릴리즈 페이지를 열어 새 버전을 직접 내려받습니다"}>
              ⬆️ 새 버전 {manualUpdate.latestVersion} —{" "}
              {updateStuck ? INSTALL_STUCK_NOTE : canInstall ? "지금 업데이트" : "다운로드"}
            </button>
          )}
          <button className="toolbtn" style={{ width: "100%", marginBottom: 6 }}
            onClick={() => setTheme((t) => (t === "dark" ? "light" : "dark"))}
            title="다크/라이트 테마 전환">
            {theme === "dark" ? "☀️ 라이트 모드" : "🌙 다크 모드"}
          </button>
          <button className="toolbtn" style={{ width: "100%" }} onClick={openLog}>
            📂 로그 열기 (재생)
          </button>
        </div>
      </aside>

      {/* ---- main ---- */}
      {statsOpen && <StatsRegistration initialHost={statsCluster ? statsCluster.addr : selected?.addr || ""} cluster={statsCluster ?? undefined} onClose={() => setStatsOpen(false)} />}
      {overviewCluster ? (
        <ClusterOverview
          clusterName={overviewCluster.name}
          hosts={overviewCluster.hosts}
          frames={frames}
          status={status}
          sysHist={sysHist}
          refreshSec={refreshSec}
          onOpenHost={selectHost}
          onConnectOne={handleConnect}
          onConnectAll={() => connectCluster(overviewCluster.hosts.map((h) => h.id))}
          onDisconnectAll={() => disconnectCluster(overviewCluster.hosts.map((h) => h.id))}
          onChangeInterval={changeInterval}
          onProcMenu={(hostId, pid, name, service, x, y) => setProcCtx({ x, y, pid, name, hostId, service })}
          capturing={Object.fromEntries(
            Object.entries(capState).map(([id, s]) => [id, (s?.running ?? 0) > 0])
          )}
          clusterId={overviewCluster.id}
          logCollect={{
            running: lcRunning,
            progress: lcProgress,
            result: lcResult,
            onStart: startLogCollect,
            cancelling: lcCancelling,
            // 취소는 요청이다. 실제로 멈춘 결과는 서버별로 결과 줄에 나온다 — 여기서
            // 「취소했습니다」라고 단정하면, 이미 검증·정리 중이라 끝까지 간 서버에 대해
            // 거짓말이 된다.
            onCancel: async () => {
              if (lcCancelling) return;
              setLcCancelling(true);
              const n = await CancelLogCollect().catch(() => 0);
              showToast(n > 0
                ? `취소를 요청했습니다 — ${n}대. 다운로드 전이면 서버 사본을 지우고, 다운로드 중이면 서버에 압축본을 남깁니다`
                : "취소할 단계가 남아 있지 않습니다 — 검증·정리 중이라 곧 끝납니다");
            },
            onOpenFolder: () => { if (lcResult?.dir) OpenLogCollectFolder(lcResult.dir); },
            onBundle: bundleLogCollect,
            onClearResult: () => { setLcResult(null); setLcProgress({}); },
            onRedownload: redownloadLogCollect,
          }}
        />
      ) : (
      <main className="main">
        <div className="main-topbar">
          {selected ? (
            <>
              {selectedClusterId && (
                <button className="toolbtn" title="클러스터 요약으로 돌아가기"
                  onClick={() => openOverview(selectedClusterId)}>
                  ← 클러스터
                </button>
              )}
              <span className="main-title">
                {selected.name}
                <span className="sub">{selected.user}@{selected.addr}</span>
              </span>
              {connected ? (
                <button className="toolbtn" onClick={() => handleDisconnect(selected.id)}>
                  연결 해제
                </button>
              ) : (
                <button className="toolbtn primary" onClick={() => handleConnect(selected.id)}>
                  연결
                </button>
              )}
              {connected && (
                <div className="viewtabs">
                  <button className={"toolbtn" + (view === "proc" ? " primary" : "")}
                    onClick={() => setView("proc")}>프로세스</button>
                  <button className={"toolbtn" + (view === "perf" ? " primary" : "")}
                    onClick={() => setView("perf")}>성능</button>
                </div>
              )}
              {view === "proc" && (
                <>
                  <input
                    className="search"
                    placeholder="이름, 서비스 또는 PID로 검색"
                    value={search}
                    onChange={(e) => setSearch(e.target.value)}
                  />
                  <label style={{ display: "flex", alignItems: "center", gap: 4, fontSize: 12, whiteSpace: "nowrap" }}
                    title="커널 스레드([대괄호] 프로세스) 숨기기">
                    <input type="checkbox" checked={hideKthreads}
                      onChange={(e) => setHideKthreads(e.target.checked)} />
                    커널 스레드 숨김
                  </label>
                  <label style={{ display: "flex", alignItems: "center", gap: 4, fontSize: 12, whiteSpace: "nowrap" }}
                    title="최상위 프로세스만 (부모 PID ≤ 1, 즉 systemd/커널 직속만)">
                    <input type="checkbox" checked={topLevelOnly}
                      onChange={(e) => setTopLevelOnly(e.target.checked)} />
                    최상위만
                  </label>
                </>
              )}
              <label className="refresh-sel" title="화면 갱신 주기 (1~60초)">
                갱신
                <select value={refreshSec} onChange={(e) => changeInterval(Number(e.target.value))}>
                  {REFRESH_OPTS.map((s) => (
                    <option key={s} value={s}>{s}초</option>
                  ))}
                </select>
              </label>
              {connected && (
                nethogs[selected.id]?.active ? (
                  <button
                    className="toolbtn"
                    disabled={nhBusy[selected.id]}
                    onClick={() => handleNethogsRollback(selected.id)}
                    title="네트워크 수집을 중지하고, 이 앱이 설치한 경우 nethogs를 제거(롤백)합니다"
                  >
                    {nhBusy[selected.id]
                      ? "처리 중…"
                      : nethogs[selected.id]?.installedByUs
                      ? "● 네트워크 롤백(제거)"
                      : "● 네트워크 수집 중지"}
                  </button>
                ) : (
                  <button
                    className="toolbtn"
                    disabled={nhBusy[selected.id]}
                    onClick={() => handleNethogsInstall(selected.id)}
                    title="nethogs로 프로세스별 네트워크 사용량 수집을 시작합니다 (없으면 오프라인 RPM 설치)"
                  >
                    {nhBusy[selected.id]
                      ? "설치 중…"
                      : caps[selected.id]?.nethogs
                      ? "네트워크 수집 시작"
                      : "네트워크 수집 (nethogs 설치)"}
                  </button>
                )
              )}
              {connected && (
                <button
                  className={"toolbtn" + (recording.active && recording.hostId === selected.id ? " danger" : "")}
                  onClick={toggleRecord}
                  title="실시간 기록을 내 PC 파일로 저장/중지 (Ctrl+S). 연결이 끊기면 자동 중지됩니다."
                >
                  {recording.active && recording.hostId === selected.id ? "■ 기록 중지" : "● 기록"}
                </button>
              )}
              {connected && (
                <button
                  className="toolbtn"
                  onClick={() => setSchedOpen(true)}
                  title="서버에서 detached로 예약 기록 (클라이언트를 꺼도 계속, 최대 7일)"
                >
                  ⏱ 예약 기록…
                </button>
              )}
              {connected && (() => {
                // No disabled state here: whether this host can capture is decided
                // inside the modal (tcpdump/sudo/storage), the way the scheduled
                // recording modal already does its own pre-flight.
                const cs = capState[selected.id];
                const capturing = (cs?.running ?? 0) > 0;
                const pending = cs?.undownloaded ?? 0;
                return (
                  <button
                    className={"toolbtn" + (capturing ? " danger pulse" : "")}
                    onClick={() => setPcapOpen(true)}
                    title="특정 포트의 패킷을 서버에서 캡쳐합니다 (앱을 닫아도 계속, 시간·용량·디스크 3중 자동중지)"
                  >
                    {capturing
                      ? "● 패킷 캡쳐 중…"
                      : pending > 0
                      ? `📡 패킷 캡쳐 (${pending})`
                      : "📡 패킷 캡쳐…"}
                  </button>
                );
              })()}
            </>
          ) : (
            <span className="main-title sub">호스트를 선택하세요</span>
          )}
        </div>

        {!selected && (
          <div className="empty">
            <div style={{ fontSize: 15 }}>왼쪽 사이드바에서 호스트를 추가하거나 선택하세요</div>
          </div>
        )}

        {selected && !frame && (
          <div className="empty">
            <div>{statusLabel(st?.state)} {st?.detail}</div>
            {st?.state !== "connecting" && st?.state !== "probing" && st?.state !== "uploading" && (
              <button className="toolbtn primary" onClick={() => handleConnect(selected.id)}>
                연결
              </button>
            )}
          </div>
        )}

        {selected && frame && view === "proc" && (
          <ProcTable
            frame={tableFrame ?? frame}
            search={search}
            hideKthreads={hideKthreads}
            topLevelOnly={topLevelOnly}
            sort={sort}
            selectedPid={selectedPid}
            onSort={onSort}
            onSelect={setSelectedPid}
            onOpen={(pid) => setDetailPid(pid)}
          />
        )}
        {selected && frame && view === "perf" && (
          <PerformanceView frame={frame} samples={sysHist[selected.id] ?? []} />
        )}

        <div className="statusline">
          {frame && <span>{frame.ncpu} vCPU · 메모리 {(frame.memTotal / 1024 / 1024).toFixed(1)} GB</span>}
          {frame && <span>프로세스 {frame.procs.length}</span>}
          {tableFrozen && view === "proc" && (
            <span className="frozen" title="종료 대상을 고르는 동안 목록 순서가 고정됩니다">⏸ 목록 고정됨</span>
          )}
          {cap && (
            <span>
              {cap.os || "?"} · 권한 {cap.sudo ? "관리자(sudo)" : "일반"} · nethogs {cap.nethogs ? "예" : "없음"}
            </span>
          )}
          <span style={{ flex: 1 }} />
          {/* Download progress lives here, not in the modal: the operator must be
              able to close the dialog and keep monitoring while GBs move. */}
          {pcapDl && (
            <span className="pcap-dl">
              📡 캡쳐 다운로드 {Math.round(pcapDl.pct)}%
              {pcapDl.total > 0 && ` (${(pcapDl.copied / 1048576).toFixed(0)} / ${(pcapDl.total / 1048576).toFixed(0)} MB)`}
              <button className="toolbtn" style={{ marginLeft: 8, padding: "1px 6px", fontSize: 11 }}
                onClick={() => CancelCaptureDownload(pcapDl.hostId, pcapDl.id)}>
                취소
              </button>
            </span>
          )}
          {recording.active ? (
            <span className="rec">● 실시간 기록 중 — {basename(recording.path)}</span>
          ) : (
            <span style={{ color: "var(--text-mute)" }}>○ 기록 안 함 (● 기록 / Ctrl+S)</span>
          )}
        </div>
      </main>
      )}

      {dialog.open && (
        <ConnectDialog
          initial={dialog.editing}
          hosts={hosts}
          onSaved={handleSaved}
          onClose={() => setDialog({ open: false })}
        />
      )}

      {(clusterDialogOpen || clusterEdit) && (
        <ClusterDialog
          editing={clusterEdit ?? undefined}
          hosts={hosts}
          onSaved={handleClusterSaved}
          onClose={() => { setClusterDialogOpen(false); setClusterEdit(null); }}
        />
      )}

      {clusterPwDialog && (() => {
        const g = clusterGroups.find((x) => x.id === clusterPwDialog.id);
        if (!g) return null;
        const connectedIds = new Set(g.hosts.filter((h) => status[h.id]?.state === "streaming").map((h) => h.id));
        return (
          <ClusterPasswordDialog
            clusterName={g.name}
            hosts={g.hosts}
            connectedIds={connectedIds}
            pwStatus={pwStatus}
            onClose={() => setClusterPwDialog(null)}
            onToast={showToast}
            onChanged={() => { void refreshHosts(); }}
          />
        );
      })()}

      {clusterCtx && (
        <ContextMenu
          x={clusterCtx.x}
          y={clusterCtx.y}
          items={[
            {
              label: "🔑 클러스터 패스워드 관리",
              onClick: () => setClusterPwDialog({ id: clusterCtx.id, name: clusterCtx.name }),
            },
            {
              label: "📥 MK119 리소스 수집 등록",
              onClick: () => {
                const g = clusterGroups.find((x) => x.id === clusterCtx.id);
                if (g) openStats({ id: g.id, name: g.name, addr: g.hosts[0]?.addr ?? "" });
              },
            },
            {
              label: "클러스터 편집",
              onClick: () => {
                const g = clusterGroups.find((x) => x.id === clusterCtx.id);
                if (g) setClusterEdit({ id: g.id, name: g.name, hosts: g.hosts });
              },
            },
            {
              label: "클러스터 삭제", danger: true,
              onClick: () => {
                const g = clusterGroups.find((x) => x.id === clusterCtx.id);
                if (g) handleClusterDelete(g.id, g.name, g.hosts.map((h) => h.id));
              },
            },
          ]}
          onClose={() => setClusterCtx(null)}
        />
      )}

      {schedOpen && selected && (
        <ScheduledModal
          hostId={selected.id}
          hostName={selected.name}
          onClose={() => setSchedOpen(false)}
          onPlay={(meta) => {
            setSchedOpen(false);
            const hid = meta.hosts?.[0]?.id;
            if (hid) {
              setDetailPid(null);
              setPlayback({ meta, hostId: hid, count: hostFrameCount(meta, hid), index: 0, frame: null, playing: false });
            }
          }}
        />
      )}

      {pcapOpen && selected && (
        <PacketCaptureModal
          hostId={selected.id}
          hostName={selected.name}
          frame={frames[selected.id] ?? null}
          connected={connected}
          dl={pcapDl}
          onDownload={(cm) => void downloadCapture(selected.id, cm)}
          onClose={() => setPcapOpen(false)}
          onToast={showToast}
        />
      )}

      {ctx && (
        <ContextMenu
          x={ctx.x}
          y={ctx.y}
          items={[
            ...(ctx.h.clusterId ? [] : [{ label: "📦 클러스터로 전환", onClick: () => void convertToCluster(ctx.h) }]),
            { label: "🔑 패스워드 관리", onClick: () => setPwDialog({ hostId: ctx.h.id, name: ctx.h.name }) },
            { label: "편집", onClick: () => setDialog({ open: true, editing: ctx.h }) },
            { label: "삭제", danger: true, onClick: () => handleDelete(ctx.h.id) },
          ]}
          onClose={() => setCtx(null)}
        />
      )}

      {procCtx && (
        <ContextMenu
          x={procCtx.x}
          y={procCtx.y}
          items={[
            {
              label: "프로세스 끝내기 (SIGTERM)",
              danger: true,
              onClick: () => setKillConfirm({ pid: procCtx.pid, name: procCtx.name, force: false, hostId: procCtx.hostId }),
            },
            {
              label: "강제 종료 (SIGKILL)",
              danger: true,
              onClick: () => setKillConfirm({ pid: procCtx.pid, name: procCtx.name, force: true, hostId: procCtx.hostId }),
            },
            ...(procCtx.service && procCtx.service.endsWith(".service")
              ? [
                  {
                    label: `서비스 재시작 (${procCtx.service})`,
                    onClick: () => setSvcConfirm({ unit: procCtx.service, name: procCtx.name, action: "restart", hostId: procCtx.hostId }),
                  },
                  {
                    label: `서비스 정지 (${procCtx.service})`,
                    danger: true,
                    onClick: () => setSvcConfirm({ unit: procCtx.service, name: procCtx.name, action: "stop", hostId: procCtx.hostId }),
                  },
                ]
              : []),
          ]}
          onClose={() => setProcCtx(null)}
        />
      )}

      {killConfirm && (() => {
        // Look up the live process so we can show how long it has been running.
        // A PID that just got recycled reads as a few seconds — the cue the user
        // needs to tell "still the same process" from "already died & reused".
        const lp = frames[killConfirm.hostId]?.procs.find((p) => p.pid === killConfirm.pid);
        const ft = frames[killConfirm.hostId]?.t ?? 0;
        const hasUptime = !!lp && lp.start > 0 && ft > 0;
        const uptimeSec = hasUptime ? ft / 1000 - lp!.start : NaN;
        return (
        <ConfirmDialog
          title={killConfirm.force ? "강제 종료(SIGKILL)" : "프로세스 종료"}
          danger
          confirmLabel={killConfirm.force ? "강제 종료" : "종료"}
          message={
            <>
              정말 종료하시겠습니까?
              <div style={{ marginTop: 10, fontWeight: 600 }}>
                {killConfirm.name} <span style={{ color: "var(--text-mute)" }}>(PID {killConfirm.pid})</span>
              </div>
              <div style={{ marginTop: 6, fontSize: 12.5 }}>
                실행 시간:{" "}
                {hasUptime ? (
                  <>
                    <b style={{ color: "var(--accent)" }}>{fmtUptime(uptimeSec)}</b>
                    <span style={{ color: "var(--text-mute)" }}> · 시작 {fmtClock(lp!.start * 1000)}</span>
                  </>
                ) : (
                  <span style={{ color: "var(--text-mute)" }}>알 수 없음</span>
                )}
              </div>
              <div style={{ marginTop: 8, fontSize: 12.5, color: "var(--text-mute)" }}>
                {killConfirm.force
                  ? "SIGKILL은 프로세스가 정리 없이 즉시 강제 종료됩니다. 저장되지 않은 작업이 손실될 수 있습니다."
                  : "저장되지 않은 작업이 손실될 수 있습니다."}
              </div>
            </>
          }
          onCancel={() => setKillConfirm(null)}
          onConfirm={() => {
            void doKill(killConfirm);
            setKillConfirm(null);
          }}
        />
        );
      })()}

      {svcConfirm && (
        <ConfirmDialog
          title={svcConfirm.action === "restart" ? "서비스 재시작" : "서비스 정지"}
          danger
          confirmLabel={svcConfirm.action === "restart" ? "재시작" : "정지"}
          message={
            <>
              {svcConfirm.action === "restart" ? "이 서비스를 재시작하시겠습니까?" : "이 서비스를 정지하시겠습니까?"}
              <div style={{ marginTop: 10, fontWeight: 600 }}>{svcConfirm.unit}</div>
              <div style={{ marginTop: 6, fontSize: 12.5, color: "var(--text-mute)" }}>
                {svcConfirm.name} · systemctl {svcConfirm.action} {svcConfirm.unit}
              </div>
              <div style={{ marginTop: 8, fontSize: 12.5, color: "var(--text-mute)" }}>
                {svcConfirm.action === "stop"
                  ? "이 서비스(관련 프로세스 전체)가 중지됩니다."
                  : "서비스가 잠시 중단됐다가 다시 시작됩니다."}
              </div>
            </>
          }
          onCancel={() => setSvcConfirm(null)}
          onConfirm={() => {
            void doService(svcConfirm);
            setSvcConfirm(null);
          }}
        />
      )}

      {detailPid != null && selectedId && (
        <DetailModal
          hostId={selectedId}
          pid={detailPid}
          current={detailProc}
          onClose={() => setDetailPid(null)}
        />
      )}

      {pwDialog && (
        <PasswordDialog
          hostId={pwDialog.hostId}
          hostName={pwDialog.name}
          connected={status[pwDialog.hostId]?.state === "streaming"}
          info={pwStatus[pwDialog.hostId]}
          currentPassword={hosts.find((h) => h.id === pwDialog.hostId)?.password ?? ""}
          onClose={() => setPwDialog(null)}
          onToast={showToast}
          onChanged={() => { void refreshHosts(); }}
        />
      )}

      {pwAlert && (() => {
        const info = pwStatus[pwAlert.hostId];
        return (
          <ConfirmDialog
            title="🔑 패스워드 만료 임박"
            confirmLabel="갱신"
            cancelLabel="무시"
            message={
              <>
                <div style={{ fontWeight: 600, marginBottom: 8 }}>{pwAlert.name}</div>
                <div style={{ fontSize: 12.5, lineHeight: 1.7 }}>
                  {info?.hasLiz && <div>liz: <b>{expLabel(info.lizExpDays)}</b></div>}
                  {info?.hasRoot && <div>root: <b>{expLabel(info.rootExpDays)}</b></div>}
                </div>
                <div style={{ marginTop: 10, fontSize: 12.5, color: "var(--text-mute)" }}>
                  Y: 현재 패스워드를 유지한 채 만료일만 갱신합니다 (현재→임시→현재).<br />
                  다른 패스워드로 바꾸려면 🔑 패스워드 관리를 이용하세요.
                </div>
              </>
            }
            onCancel={() => { dismissPw(pwAlert.hostId); setPwAlert(null); }}
            onConfirm={() => {
              const { hostId, name } = pwAlert;
              dismissPw(hostId);
              setPwAlert(null);
              void alertRenew(hostId, name);
            }}
          />
        );
      })()}

      {(updateMsg || toast) && <div className="toast">{updateMsg || toast}</div>}

      {releaseNotes && (
        <div
          onClick={dismissReleaseNotes}
          style={{
            position: "fixed", inset: 0, zIndex: 1000,
            background: "rgba(0,0,0,0.5)",
            display: "flex", alignItems: "center", justifyContent: "center",
          }}
        >
          <div
            onClick={(e) => e.stopPropagation()}
            style={{
              width: "min(560px, 90vw)", maxHeight: "80vh", overflow: "auto",
              background: "var(--panel, #262626)", color: "var(--fg, #eee)",
              border: "1px solid #444", borderRadius: 8, padding: "18px 20px",
              boxShadow: "0 8px 32px rgba(0,0,0,0.4)",
            }}
          >
            <div style={{ fontSize: 16, fontWeight: 600, marginBottom: 10 }}>
              🎉 rtaskmgr {releaseNotes.version} 업데이트됨
            </div>
            <pre style={{
              whiteSpace: "pre-wrap", wordBreak: "break-word", margin: 0,
              fontFamily: "inherit", fontSize: 13, lineHeight: 1.5,
            }}>
              {releaseNotes.notes || "이 버전의 릴리스 노트가 없습니다."}
            </pre>
            <div style={{ textAlign: "right", marginTop: 16 }}>
              <button className="toolbtn primary" onClick={dismissReleaseNotes}>
                확인
              </button>
            </div>
          </div>
        </div>
      )}
    </div>
  );
}

function statusLabel(s?: string): string {
  switch (s) {
    case "connecting": return "연결 중…";
    case "probing": return "호스트 점검 중…";
    case "uploading": return "샘플러 업로드 중…";
    case "streaming": return "데이터 수신 대기 중…";
    case "error": return "오류:";
    case "stopped": return "연결 종료됨.";
    default: return "연결되지 않음.";
  }
}

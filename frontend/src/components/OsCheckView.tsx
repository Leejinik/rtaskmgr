// 점검 — 클러스터 뷰의 여섯 번째 모드 (OQT-323 여섯 번째).
//
// rtaskmgr 가 직접 점검한다(2026-11-16 결정: 점검 표준을 rtaskmgr 로 옮김). 고른 서버에서 동시에
// 조회 명령만 실행하고(서버에 파일을 올리지 않음), 판정은 앱이 한다. 접속 정보는 각 서버의 기존 설정에서
// 그때그때 읽고 앱·결과·로그에 남기지 않는다. 결과(JSON)는 이 PC 의 ~/.rtaskmgr/oscheck/<서버>/<일시>/ 에 보관.
// 화면에는 전체 나열 대신 조치가 필요한 것만: 크리티컬 / 경고 / 서버 간 불일치.
// 같은 점검 결과에서 서버마다 HTML(사람용)과 patchmap 업로드용 JSON 을 함께 만든다. JSON 에는 작업 전/후가
// 들어가므로 점검할 때마다 사람이 고른다(기본값 없음 — 잘못 붙은 전/후는 patchmap 에서 티가 안 나서).
// 서버 연결(모니터링)은 필요 없다 — 점검마다 짧은 연결을 따로 연다.
import { useEffect, useMemo, useRef, useState } from "react";
import { host } from "../../wailsjs/go/models";
import { OSCheckRun, OSCheckCancel, OSCheckLast, OSCheckOpenFolder, OSCheckSaveHTML, OSCheckSaveAllHTML, OSCheckSaveUpload, OSCheckSaveAllUpload, OSCheckPreflight } from "../../wailsjs/go/main/App";
import { EventsOn } from "../../wailsjs/runtime";

interface Props {
  hosts: host.Host[];
}

const ERR_KIND: Record<string, string> = {
  connect: "접속 실패",
  privilege: "권한 없음(sudo 설정 필요)",
  no_liz: "/usr/local/liz 없음",
  timeout: "시간 초과",
  cancelled: "중단",
  script: "점검 명령이 끝까지 돌지 않음",
};
const SEV: Record<string, [string, string]> = {
  critical: ["크리티컬", "gt-v-bad"],
  warning: ["경고", "gt-v-warn"],
  mismatch: ["불일치", "gt-v-warn"],
};
const TIMEOUTS = [300, 600, 1200];
const PHASE: Record<string, string> = { before: "작업 전", after: "작업 후" };

export default function OsCheckView({ hosts }: Props) {
  const [picked, setPicked] = useState<Record<string, boolean>>(() => Object.fromEntries(hosts.map((h) => [h.id, true])));
  const [lang, setLang] = useState("ko");
  const [timeoutSec, setTimeoutSec] = useState(600);
  // 작업 전/후: 점검마다 새로 고른다(끝나면 비움). patchmap JSON 의 phase.
  const [phase, setPhase] = useState("");
  const [running, setRunning] = useState(false);
  const [elapsed, setElapsed] = useState(0);
  const [err, setErr] = useState("");
  const [live, setLive] = useState<Record<string, { stage: string; line: string }>>({});
  const [result, setResult] = useState<any>(null);
  const [saved, setSaved] = useState("");
  const [access, setAccess] = useState<any[] | null>(null);
  const alive = useRef(true);

  async function saveHTML(fn: () => Promise<string>) {
    setErr(""); setSaved("");
    try {
      const p = await fn();
      if (p && alive.current) setSaved(`저장했습니다: ${p}`);
    } catch (e: any) {
      if (alive.current) setErr(String(e?.message ?? e));
    }
  }

  const ids = useMemo(() => hosts.filter((h) => picked[h.id]).map((h) => h.id), [hosts, picked]);
  const nameOf = (id: string) => hosts.find((h) => h.id === id)?.name || id;

  useEffect(() => {
    alive.current = true;
    const off = EventsOn("osCheck", (e: any) => {
      if (!alive.current) return;
      setLive((m) => ({ ...m, [e.hostId]: { stage: e.stage, line: e.line } }));
    });
    return () => { alive.current = false; off(); };
  }, []);
  useEffect(() => {
    OSCheckLast(ids).then((r) => { if (alive.current && !running && r) setResult(r); });
  }, [ids.join(",")]);
  // 시작 전 권한 확인: 계정이 root 이거나 sudo 가 되는지 (서버에서는 id -u 만 실행)
  useEffect(() => {
    setAccess(null);
    if (ids.length === 0) return;
    OSCheckPreflight(ids).then((r) => { if (alive.current) setAccess(r ?? []); }).catch(() => {});
  }, [ids.join(",")]);
  const accessBad = (access ?? []).filter((a: any) => !a.ok);
  useEffect(() => {
    if (!running) return;
    const t0 = Date.now();
    const iv = setInterval(() => setElapsed(Math.floor((Date.now() - t0) / 1000)), 500);
    return () => clearInterval(iv);
  }, [running]);

  async function run() {
    if (ids.length === 0) { setErr("점검할 서버를 하나 이상 고르세요."); return; }
    if (!phase) { setErr("작업 전인지 후인지 먼저 고르세요."); return; }
    setRunning(true); setElapsed(0); setErr(""); setSaved(""); setLive({});
    try {
      const got = await OSCheckRun(ids, lang, timeoutSec, phase);
      if (alive.current) { setResult(got); setPhase(""); }
    } catch (e: any) {
      if (alive.current) setErr(String(e?.message ?? e));
    } finally {
      if (alive.current) setRunning(false);
    }
  }

  const hostsOut: any[] = result?.hosts ?? [];
  const findings: any[] = [
    ...hostsOut.flatMap((h) => (h.report?.findings ?? []).map((f: any) => ({ ...f, hostName: h.hostName }))),
    ...(result?.cluster ?? []).map((f: any) => ({ ...f, hostName: "서버 간" })),
  ];
  const order = { critical: 0, warning: 1, mismatch: 2 } as Record<string, number>;
  findings.sort((a, b) => (order[a.severity] - order[b.severity]) || a.hostName.localeCompare(b.hostName) || a.key.localeCompare(b.key));
  const reports = hostsOut.filter((h) => h.report);
  const versionNames: string[] = Array.from(new Set(reports.flatMap((h) => (h.report.versions ?? []).map((v: any) => v.name))));
  const sum = result?.summary;

  return (
    <div className="lc-wrap">
      <div className="lc-bar">
        <label className="mini-sel" title="patchmap JSON 에 들어갑니다. 점검할 때마다 고르세요">
          <select value={phase} disabled={running} onChange={(e) => setPhase(e.target.value)}
            className={phase ? "" : "lc-bad"}>
            <option value="">작업 전/후 고르기</option>
            <option value="before">작업 전</option><option value="after">작업 후</option>
          </select>
        </label>
        <button className="toolbtn primary" disabled={running || !phase} onClick={run}
          title={phase ? "고른 서버를 동시에 점검합니다 (조회 명령만, 서버에 파일을 남기지 않음)" : "작업 전/후를 먼저 고르세요"}>
          {running ? `점검 중… ${elapsed}초` : "▶ 점검"}
        </button>
        {running && <button className="toolbtn danger" onClick={() => OSCheckCancel()}>■ 중단</button>}
        <label className="mini-sel" title="결과의 설명 칸 언어">
          언어
          <select value={lang} disabled={running} onChange={(e) => setLang(e.target.value)}>
            <option value="ko">한국어</option><option value="en">English</option><option value="ja">日本語</option>
          </select>
        </label>
        <label className="mini-sel" title="서버 한 대의 점검이 이 시간을 넘으면 멈추고 정리합니다">
          제한
          <select value={timeoutSec} disabled={running} onChange={(e) => setTimeoutSec(Number(e.target.value))}>
            {TIMEOUTS.map((s) => <option key={s} value={s}>{s / 60}분</option>)}
          </select>
        </label>
        {hosts.map((h) => (
          <label key={h.id} className="lc-check">
            <input type="checkbox" checked={!!picked[h.id]} disabled={running}
              onChange={(e) => setPicked((p) => ({ ...p, [h.id]: e.target.checked }))} />
            {h.name || h.addr}
          </label>
        ))}
        <span style={{ flex: 1 }} />
        <button className="toolbtn" onClick={() => OSCheckOpenFolder("")} title="보관 폴더 열기">📂 보관 폴더</button>
      </div>

      <div className="lc-dim gt-note">
        rtaskmgr 가 직접 점검합니다 — 서버에는 조회 명령만 보내고 파일을 올리거나 남기지 않습니다. root(sudo) 권한이 필요하고,
        DB·Redis·ClickHouse 접속 정보는 서버의 기존 설정에서 그때그때 읽습니다(앱·결과에 남기지 않음). 서버 연결은 필요 없습니다.
      </div>

      {access === null && ids.length > 0 && <div className="lc-dim">계정 권한 확인 중…</div>}
      {accessBad.map((a: any) => (
        <div key={a.hostId} className="lc-warn">⚠ {nameOf(a.hostId)}: {a.msg}</div>
      ))}
      {access !== null && accessBad.length === 0 && ids.length > 0 && (
        <div className="lc-dim">계정 권한 확인됨 — {(access ?? []).map((a: any) => `${nameOf(a.hostId)} ${a.root ? "root" : "sudo"}`).join(", ")}</div>
      )}
      {err && <div className="lc-err">{err}</div>}
      {saved && <div className="lc-dim">{saved}</div>}
      {result?.rulesErr && <div className="lc-warn">{result.rulesErr}</div>}

      {(running || Object.keys(live).length > 0) && (
        <table className="gt-table">
          <thead><tr><th>서버</th><th>단계</th><th>마지막 출력</th></tr></thead>
          <tbody>
            {ids.map((id) => (
              <tr key={id}>
                <td>{nameOf(id)}</td>
                <td>{live[id]?.stage ?? "대기"}</td>
                <td className={live[id]?.stage === "error" ? "lc-bad" : "lc-dim"}>{live[id]?.line ?? ""}</td>
              </tr>
            ))}
          </tbody>
        </table>
      )}

      {result && !running && (
        <div className="cc-body">
          <h4 className="cc-h">
            {sum ? `크리티컬 ${sum.critical} / 경고 ${sum.warning} / 불일치 ${sum.mismatch}` : ""}
            <span className="lc-dim"> · {new Date(result.at).toLocaleString()}{PHASE[result.phase] ? ` · ${PHASE[result.phase]}` : ""}</span>
            {" "}
            <button className="toolbtn" disabled={!hostsOut.some((h) => h.localPath)}
              onClick={() => saveHTML(() => OSCheckSaveAllHTML(hostsOut.filter((h) => h.localPath).map((h) => h.hostId)))}
              title="점검한 서버들의 보고서를 고른 폴더에 os_check_report_<호스트>.html 로 저장합니다">💾 모두 HTML 저장</button>
            {" "}
            <button className="toolbtn" disabled={!hostsOut.some((h) => h.uploadPath)}
              onClick={() => saveHTML(() => OSCheckSaveAllUpload(hostsOut.filter((h) => h.uploadPath).map((h) => h.hostId)))}
              title="같은 점검 결과로 만든 patchmap 업로드용 JSON(서버마다 한 개)을 고른 폴더에 저장합니다">💾 모두 patchmap JSON 저장</button>
          </h4>

          <table className="gt-table">
            <thead><tr><th>서버</th><th>결과</th><th>역할</th><th>권한</th><th className="num">걸린 시간</th><th>보관</th></tr></thead>
            <tbody>
              {hostsOut.map((h) => {
                const r = h.result;
                return (
                  <tr key={h.hostId}>
                    <td>{h.hostName}</td>
                    <td className={r.ok ? "" : "lc-bad"} title={r.err}>
                      {r.ok ? `완료 (${h.report?.items?.length ?? 0}항목)` : `${ERR_KIND[r.errKind] ?? r.errKind}: ${r.err}`}
                      {(r.notes ?? []).map((n: string, i: number) => <div key={i} className="gt-v-warn">{n}</div>)}
                      {(h.report?.warnings ?? []).length > 0 && <span className="gt-v-warn" title={h.report.warnings.join("\n")}> · 형식 다름 {h.report.warnings.length}</span>}
                    </td>
                    <td>{h.report?.role ?? ""}</td>
                    <td>{r.elevation ?? ""}</td>
                    <td className="num">{(r.durationMs / 1000).toFixed(1)}초</td>
                    <td>{h.localPath ? <>
                      <button className="toolbtn" onClick={() => saveHTML(() => OSCheckSaveHTML(h.hostId))}
                        title="현장 점검 스크립트와 같은 모양의 HTML 보고서를 저장합니다">💾 HTML 저장</button>
                      {" "}{h.uploadPath
                        ? <button className="toolbtn" onClick={() => saveHTML(() => OSCheckSaveUpload(h.hostId))}
                            title={`같은 점검 결과로 만든 patchmap 업로드용 JSON 을 저장합니다 (${h.uploadName})`}>💾 patchmap용 JSON 저장</button>
                        : null}
                      {" "}<button className="toolbtn" onClick={() => OSCheckOpenFolder(h.localPath)} title="보관 폴더 열기 (HTML·JSON 이 함께 있음)">📂</button>
                      {h.uploadErr && <div className="gt-v-warn">{h.uploadErr}</div>}
                    </> : ""}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>

          <h4 className="cc-h">조치가 필요한 항목</h4>
          {findings.length === 0 ? <div className="lc-dim">없음</div> : (
            <table className="gt-table">
              <thead><tr><th>구분</th><th>서버</th><th>항목</th><th>내용</th><th>값</th></tr></thead>
              <tbody>
                {findings.map((f, i) => (
                  <tr key={i}>
                    <td><span className={"gt-badge " + (SEV[f.severity]?.[1] ?? "")}>{SEV[f.severity]?.[0] ?? f.severity}</span></td>
                    <td>{f.hostName}</td><td><code>{f.key}</code></td>
                    <td>{f.message}{f.reason && <div className="lc-bad">원인: {f.reason}</div>}</td>
                    <td className="lc-dim">{f.value ?? ""}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
          <div className="lc-dim cc-foot">
            규칙·표준 값·무시 목록은 <code>{result.rulesPath}</code> 에 두면 기본 규칙에 더해집니다
            (형식: {"{"}"rules":[…], "standard":{"{"}"키":"값"{"}"}, "ignore":[{"{"}"key":"module:LizLogBackup","host":"server_*"{"}"}]{"}"}).
            「Check not required」(역할상 점검 안 함)은 이상으로 치지 않습니다.
          </div>

          {reports.length > 0 && (
            <>
              <h4 className="cc-h">버전</h4>
              <table className="gt-table">
                <thead><tr><th>구성 요소</th>{reports.map((h) => <th key={h.hostId}>{h.hostName}</th>)}</tr></thead>
                <tbody>
                  {versionNames.map((n) => {
                    const vals = reports.map((h) => (h.report.versions ?? []).find((v: any) => v.name === n)?.value);
                    const shown = vals.filter((v) => v !== undefined);
                    const differs = new Set(shown).size > 1;
                    return (
                      <tr key={n}>
                        <td>{n}</td>
                        {vals.map((v, i) => <td key={i} className={differs ? "gt-v-warn" : ""}>{v === undefined ? "—" : v || "(버전 파일 없음)"}</td>)}
                      </tr>
                    );
                  })}
                </tbody>
              </table>
            </>
          )}
        </div>
      )}

      {!result && !running && (
        <div className="lc-dim gt-empty">작업 전/후를 고르고 ‘▶ 점검’을 누르면 고른 서버를 동시에 점검하고, 조치가 필요한 것만 모아 보여 줍니다.
          서버마다 HTML 보고서와 patchmap 업로드용 JSON 이 같은 결과로 함께 만들어집니다.</div>
      )}
    </div>
  );
}

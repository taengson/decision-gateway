import React, { useEffect, useState } from 'react';
import { createRoot } from 'react-dom/client';
import { Call } from '@wailsio/runtime';
import './style.css';

type Mapping = {prefix:string; target_url:string; type?:string; active?:boolean; api_key_file?:string};
type Config = {listen?:string; mappings:Mapping[]; private?:{public_origin:string; cert_file:string; key_file:string; client_cidrs:string[]}};
type Event = {time:string; request_id:string; server_id:string; status:number; duration_ns:number};
type Status = {State:string; RecoveryError:boolean; Recent:Event[]|null; Total:number; Errors4:number; Errors5:number; Dropped:number; DurationTotal:number};
const call = <T,>(method:string, ...args:unknown[]):Promise<T> => Call.ByName(`main.Service.${method}`, ...args);
const names:Record<string,string> = {needs_config:'설정 필요',stopped:'중지',checking:'검사 중',starting:'시작 중',running:'수신 준비',stopping:'종료 중',start_failed:'시작 실패',exited:'비정상 종료',recovery_failed:'복구 실패'};
const fresh:Config = {listen:'127.0.0.1:8080',mappings:[]};
const normalize = (c:Config):Config => ({...c,mappings:c.mappings ?? [],...(c.private ? {private:{...c.private,client_cidrs:c.private.client_cidrs ?? []}} : {})});

function App() {
  const [config,setConfig] = useState<Config>(fresh), [saved,setSaved] = useState('');
  const [savedConfig,setSavedConfig] = useState<Config|null>(null), [diagnostic,setDiagnostic] = useState('');
  const [status,setStatus] = useState<Status|null>(null), [busy,setBusy] = useState(false), [error,setError] = useState(''), [notice,setNotice] = useState('');
  const [tab,setTab] = useState('overview'), [path,setPath] = useState(''), [tlsDir,setTlsDir] = useState('');
  const dirty = JSON.stringify(config) !== saved;
  const refresh = async () => { try { setStatus(await call<Status>('Status')); } catch { setError('상태를 읽지 못했습니다.'); } };
  useEffect(() => { void refresh(); void call<Status>('Status').then(s => { if (s.State !== 'needs_config') return call<Config>('Saved').then(value => {const c=normalize(value);setConfig(c); setSavedConfig(c); setSaved(JSON.stringify(c));}); }).catch(() => setError('저장 설정을 읽지 못했습니다. 설정 파일 및 권한을 확인하세요.')); const id = setInterval(() => void refresh(), 1500); return () => clearInterval(id); }, []);
  const run = async (fn:()=>Promise<unknown>, success:string) => { if (busy) return; setBusy(true); setError(''); setNotice(''); try { await fn(); setNotice(success); } catch(e) { setError(String(e)); } finally { await refresh(); setBusy(false); } };
  const currentRunning = status && ['running','starting','checking','stopping'].includes(status.State);
  const confirmStop = () => !currentRunning || window.confirm('실행 중인 중계가 중단됩니다. 계속하시겠습니까?');
  const updateMap = (i:number, m:Mapping) => setConfig({...config, mappings:config.mappings.map((x,j)=>i===j?m:x)});
  const privateSet = (key:string,value:string|string[]) => setConfig({...config,private:{...config.private!,[key]:value}});
  return <main><header><h1>Decision Gateway</h1><p>로컬 게이트웨이 관리</p></header>
    <nav aria-label="화면"><button onClick={()=>setTab('overview')}>개요</button><button onClick={()=>setTab('settings')}>설정</button><button onClick={()=>setTab('requests')}>최근 요청</button><button onClick={()=>setTab('diagnostics')}>진단</button></nav>
    {error && <p role="alert" className="error">오류: {error}</p>}{notice && <p role="status">{notice}</p>}
    {tab==='overview' && <section><h2>실행 상태</h2><p>{status ? (names[status.State] ?? status.State) : '상태 확인 중'}</p><p>실행 상태는 대상 연결 성공이나 실제 중계 성공을 의미하지 않습니다.</p>{status?.RecoveryError && <p className="error">복구 실패: 이전 설정과 참조 파일을 확인하세요.</p>}
      <p>저장 설정과 편집 내용: {saved ? (dirty?'미저장 변경 있음':'동일') : '저장 설정 없음'}. 실행 중 저장한 설정은 자동 적용되지 않습니다.</p>
      <div className="actions"><button disabled={busy || !status || status.State==='needs_config' || !!currentRunning} onClick={()=>void run(()=>call('Start'),'시작 요청 완료')}>저장 설정 시작</button><button disabled={busy || !currentRunning} onClick={()=>{if(confirmStop()) void run(()=>call('Stop',true),'중지 완료');}}>종료</button><button disabled={busy || !currentRunning} onClick={()=>{if(window.confirm('중지 후 저장된 설정으로 다시 시작합니다. 중계가 중단됩니다. 계속합니까?')) void run(async()=>{await call('Stop',true);await call('Start');},'저장 설정으로 재시작 완료');}}>재시작</button></div>
      <p>게이트웨이의 / 는 관리 화면이 아닙니다. 미등록 경로는 404, 대상 중계 실패는 502일 수 있습니다.</p></section>}
    {tab==='settings' && <section><h2>설정</h2><p>참조 파일은 절대 경로를 입력하세요. 키 또는 인증서 내용은 입력하지 않습니다. 도메인 검사는 CLI가 수행합니다.</p>
      <label>수신 주소<input value={config.listen ?? ''} onChange={e=>setConfig({...config,listen:e.target.value})}/></label>
      <h3>매핑</h3>{config.mappings.map((m,i)=><fieldset key={i}><legend>서비스 {i+1}</legend>
        <label>경로 접두사<input value={m.prefix} onChange={e=>updateMap(i,{...m,prefix:e.target.value})}/></label>
        <label>대상 URL<input value={m.target_url} onChange={e=>updateMap(i,{...m,target_url:e.target.value})}/></label>
        <label>유형<input value={m.type ?? ''} onChange={e=>updateMap(i,{...m,type:e.target.value})}/></label>
        <label>API 키 파일 경로<input value={m.api_key_file ?? ''} onChange={e=>updateMap(i,{...m,api_key_file:e.target.value})}/></label>
        <label>활성 설정<select value={m.active===undefined?'default':String(m.active)} onChange={e=>{const next={...m}; if(e.target.value==='default') delete next.active; else next.active=e.target.value==='true'; updateMap(i,next);}}><option value="default">기본값</option><option value="true">활성</option><option value="false">비활성</option></select></label>
        <button onClick={()=>setConfig({...config,mappings:config.mappings.filter((_,j)=>i!==j)})}>매핑 삭제</button></fieldset>)}
      <button onClick={()=>setConfig({...config,mappings:[...config.mappings,{prefix:'',target_url:''}]})}>매핑 추가</button>
      <h3>비공개 HTTPS</h3><label><input type="checkbox" checked={!!config.private} onChange={e=>{const c={...config}; if(e.target.checked) c.private={public_origin:'',cert_file:'',key_file:'',client_cidrs:[]}; else delete c.private; setConfig(c);}}/> 비공개 HTTPS 사용</label>
      {config.private && <fieldset><label>공개 Origin<input value={config.private.public_origin} onChange={e=>privateSet('public_origin',e.target.value)}/></label><label>인증서 파일<input value={config.private.cert_file} onChange={e=>privateSet('cert_file',e.target.value)}/></label><label>개인키 파일<input value={config.private.key_file} onChange={e=>privateSet('key_file',e.target.value)}/></label><label>허용 CIDR (줄 단위)<textarea value={config.private.client_cidrs.join('\n')} onChange={e=>privateSet('client_cidrs',e.target.value.split('\n'))}/></label></fieldset>}
      <h3>JSON 가져오기 / 내보내기</h3><label>JSON 절대 경로<input value={path} onChange={e=>setPath(e.target.value)}/></label><label>TLS 상대 경로 기준: 원래 실행 디렉터리의 절대 경로<input value={tlsDir} onChange={e=>setTlsDir(e.target.value)}/></label><p>상대 API 키 경로는 JSON 디렉터리 기준입니다. TLS 경로가 상대 경로라면 원래 실행 디렉터리를 직접 확인해 입력하세요.</p>
      <div className="actions"><button disabled={busy} onClick={()=>{if(!dirty || window.confirm('편집 중인 내용을 버리고 가져오시겠습니까?')) void run(async()=>setConfig(normalize(await call<Config>('Import',path,tlsDir))),'가져왔습니다. 저장 전 설정입니다.');}}>가져오기</button><button disabled={busy} onClick={()=>void run(()=>call('Export',config,path,false),'내보내기 완료')}>새 파일로 내보내기</button><button disabled={busy} onClick={()=>{if(window.confirm('기존 파일을 덮어씁니다. 계속하시겠습니까?')) void run(()=>call('Export',config,path,true),'내보내기 완료');}}>덮어써서 내보내기</button></div>
      <div className="actions"><button disabled={busy} onClick={()=>void run(()=>call('Check',config),'CLI 설정 검사 통과')}>검사</button><button disabled={busy} onClick={()=>void run(async()=>{await call('Save',config); setSavedConfig(config); setSaved(JSON.stringify(config));setDiagnostic('');},'저장 완료. 실행 중인 설정은 바뀌지 않습니다.')}>검사 후 저장</button><button disabled={busy} onClick={()=>{if(confirmStop()) void run(async()=>{await call('Apply',config,true); setSavedConfig(config);setSaved(JSON.stringify(config));setDiagnostic('');},'검사 및 적용 완료');}}>검사 후 적용 및 시작</button><button disabled={busy} onClick={()=>{if(confirmStop() && window.confirm('이전 설정을 복구하고 시작합니까?')) void run(async()=>{await call('Recover',true); const c=normalize(await call<Config>('Saved'));setConfig(c);setSavedConfig(c);setSaved(JSON.stringify(c));setDiagnostic('');},'복구 완료');}}>이전 설정 복구</button></div></section>}
    {tab==='requests' && <section><h2>최근 요청</h2>{status ? <p>현재 실행 구간: 총 {status.Total}건 · 4xx {status.Errors4}건 · 5xx {status.Errors5}건 · 평균 {status.Total ? (status.DurationTotal/status.Total/1e6).toFixed(1) : '—'} ms · 누락 {status.Dropped}건</p> : <p>상태 확인 중</p>}<p>SSE 지연은 요청 완료까지의 시간입니다. 상세 목록은 메모리의 최근 200건이며 내용은 수집하지 않습니다.</p><table><thead><tr><th>시각</th><th>요청 ID</th><th>서비스 ID</th><th>상태</th><th>지연 ms</th></tr></thead><tbody>{(status?.Recent ?? []).slice().reverse().map((r,i)=><tr key={i}><td>{new Date(r.time).toLocaleString()}</td><td>{r.request_id}</td><td>{r.server_id}</td><td>{r.status}</td><td>{(r.duration_ns/1e6).toFixed(1)}</td></tr>)}</tbody></table></section>}
    {tab==='diagnostics' && <section><h2>대상 연결 진단</h2><p>저장된 설정의 대상만 검사합니다. 현재 실행 설정과 다를 수 있습니다. HTTP는 TCP 연결만, HTTPS는 TCP 및 인증서 신뢰·호스트 일치만 검사하며 본문이나 키를 전송하지 않습니다. 성공은 실제 서비스 요청 성공을 보장하지 않습니다. 제한 시간은 3초입니다.</p>{!savedConfig && <p>저장된 설정이 없습니다.</p>}{savedConfig?.mappings.map((m,i)=><p key={i}>서비스 {i+1} ({m.prefix}) <button disabled={busy} onClick={()=>void run(async()=>{setDiagnostic('검사 중');const d=await call<{result:string;checked_at:string}>('Diagnose',i);const labels:Record<string,string>={tcp_ok:'TCP 연결 성공',tls_ok:'TLS 인증서 검증 성공',failed:'연결 또는 인증서 검증 실패',timeout:'시간 초과',cancelled:'취소됨'};setDiagnostic(`서비스 ${i+1}: ${labels[d.result] ?? d.result} (${new Date(d.checked_at).toLocaleString()})`);},'진단 완료')}>검사</button></p>)}<button onClick={()=>void call('CancelDiagnostic')}>진단 취소</button><p role="status">{diagnostic || '아직 검사하지 않음'}</p></section>}
  </main>;
}
createRoot(document.getElementById('root')!).render(<App/>);

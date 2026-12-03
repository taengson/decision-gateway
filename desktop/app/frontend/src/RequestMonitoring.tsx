import React, {useEffect, useRef, useState} from 'react';
import {Call} from '@wailsio/runtime';
import './monitoring.css';
import {MonitoringHistory} from './MonitoringHistory';

type Metric={incoming:number;ended:number;known:number;errors4:number;errors5:number;p50_ms:number|null;p95_ms:number|null;active:number};
type Service={id:string;prefix:string;enabled:boolean};
type Row=Service&Metric&{last:string|null};
type Point=Metric&{time:string;observed:boolean};
type Client=Metric&{ip:string;last:string|null};
type RecordItem={client_ip?:string;run_id:string;request_id:string;server_id:string;prefix:string;config_version:string;time:string;started_at:string;method:string;kind:string;status:number;status_source:string;outcome:string;error_code:string;error_stage:string;duration_ns:number;connect_ns?:number;tls_ns?:number;upstream_ttfb_ns?:number};
type Cursor={time:string;run_id:string;request_id:string};
type View={stored?:boolean;bucket_minutes?:number;next_cursor?:Cursor;storage_error?:string;now:string;until:string;since:string;collected_since:string|null;observed:boolean;running:boolean;supported:boolean;incomplete:boolean;dropped_events:number;current_active:number;metrics:Metric;catalog:Service[]|null;services:Row[];clients:Client[];points:Point[];errors:{code:string;count:number}[];records:RecordItem[];detail_count:number;detail_limited:boolean};
const errorNames:Record<string,string>={connection_refused:'TCP 연결 거부',connection_timeout:'TCP 연결 시간 초과',connection_failure:'TCP 연결 실패',tls_failure:'TLS 협상 실패',response_timeout:'응답 대기 시간 초과',deadline:'처리 제한시간 초과',upstream_4xx:'업스트림 4xx',upstream_5xx:'업스트림 5xx',client_canceled:'클라이언트 취소',transfer_failure:'전송 중 실패',invalid_request:'잘못된 요청',access_denied:'접근 거부',unregistered_path:'미등록 경로',concurrency_limit:'동시 요청 제한',size_limit:'요청 크기 제한',discovery_no_match:'서비스 탐색 결과 없음',discovery_unavailable:'서비스 탐색 불가',upstream_failure:'업스트림 응답 실패',observation_gap:'종료 관측 누락 · 결과 미확인',process_interrupted:'실행 중단 · 결과 미확인',unknown:'분류 불가'};
const outcomes:Record<string,string>={completed:'완료',failed:'실패',canceled:'취소',interrupted:'중단'};
const stages:Record<string,string>={gateway:'Gateway',client:'클라이언트',connect:'TCP 연결',tls:'TLS 협상',response:'업스트림 응답',transfer:'본문 전송',discovery:'서비스 탐색'};
const time=(s:string)=>new Date(s).toLocaleTimeString('ko-KR',{hour:'2-digit',minute:'2-digit',second:'2-digit'});
const shortTime=(s:string)=>new Date(s).toLocaleTimeString('ko-KR',{hour:'2-digit',minute:'2-digit'});
const ms=(n:number|null|undefined)=>n==null?'—':n>=1000?`${(n/1000).toFixed(2)} s`:`${n.toFixed(1)} ms`;
const count=(n:number)=>n.toLocaleString('ko-KR');
const ratio=(m:Metric)=>m.known?`${(m.errors5/m.known*100).toFixed(1)}%`:'—';
const kindName=(s:string)=>s==='websocket'?'WebSocket':s==='sse'?'SSE':s==='pending'?'판별 대기':'HTTP';
function Trend({points,latency,composition,choose,stored=false}:{points:Point[];latency?:boolean;composition?:boolean;choose:(minute:number)=>void;stored?:boolean}) {
 const tick=(s:string)=>stored?new Date(s).toLocaleString('ko-KR',{month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',hour12:false}):shortTime(s);
 const width=840,height=188,left=48,right=14,top=18,bottom=32,w=width-left-right,h=height-top-bottom;
 const max=Math.max(1,...points.map(p=>latency?p.p95_ms??0:Math.max(p.incoming,p.ended)));
 const x=(i:number)=>left+(i+.5)*w/Math.max(1,points.length), y=(v:number)=>top+h-v/max*h;
 const lines=(field:'p50_ms'|'p95_ms')=>points.map((p,i)=>p.observed&&p[field]!=null?`${i>0&&points[i-1].observed&&points[i-1][field]!=null?'L':'M'}${x(i)},${y(p[field]!)}`:'').join(' ');
 return <svg className="monitor-trend" viewBox={`0 0 ${width} ${height}`} role="group" aria-label={latency?'일반 HTTP p50·p95 추이, 단위 밀리초':stored?'저장된 종료 요청 수. 막대를 선택해 해당 구간 조회':composition?'분당 종료 요청 상태 구성. 막대를 선택해 해당 분 조회':'분당 유입·종료 요청 수. 막대를 선택해 해당 분 조회'}>
 {[0,.5,1].map(t=><g key={t}><line x1={left} x2={width-right} y1={y(max*t)} y2={y(max*t)} className="monitor-grid"/><text x={left-9} y={y(max*t)+4} textAnchor="end">{latency?Math.round(max*t):Math.ceil(max*t)}</text></g>)}
 {points.map((p,i)=><g key={p.time}>
 {!p.observed&&<rect x={left+i*w/points.length} y={top} width={w/points.length} height={h} fill="#edf0f0"><title>{tick(p.time)} 기록·수집 확인 불가</title></rect>}
 {!latency&&(p.observed||p.incoming+p.ended>0)&&<g role="button" tabIndex={0} aria-label={`${tick(p.time)} ${stored?'저장':'유입'} ${stored?p.ended:p.incoming}건, 종료 ${p.ended}건. 이 구간 선택`} onClick={()=>choose(Math.floor(Date.parse(p.time)/60000))} onKeyDown={e=>{if(e.key==='Enter'||e.key===' '){e.preventDefault();choose(Math.floor(Date.parse(p.time)/60000));}}} className="monitor-chart-pick">
 <title>{tick(p.time)} · 유입 {p.incoming} · 종료 {p.ended} · 4xx {p.errors4} · 5xx {p.errors5}</title>
 <rect x={left+i*w/points.length} y={top} width={w/points.length} height={h} fill="transparent"/>
 {!composition&&!stored&&<rect x={x(i)-w/points.length*.36} y={y(p.incoming)} width={w/points.length*.28} height={h*p.incoming/max} fill="#b4d0c5"/>}
 <rect x={composition?x(i)-w/points.length*.25:x(i)} y={y(p.ended)} width={w/points.length*.28} height={h*p.ended/max} fill="#397460"/>
 {composition&&<><rect x={x(i)-w/points.length*.25} y={y(p.errors4+p.errors5)} width={w/points.length*.28} height={h*p.errors4/max} fill="#c7a66e"/><rect x={x(i)-w/points.length*.25} y={y(p.errors5)} width={w/points.length*.28} height={h*p.errors5/max} fill="#bd7566"/></>}
 </g>}
 {(i===0||i===points.length-1||(points.length>10&&i===Math.floor(points.length/2)))&&<text x={x(i)} y={height-8} textAnchor="middle">{tick(p.time)}</text>}
 </g>)}
 {latency&&<><path d={lines('p50_ms')} className="monitor-line median"/><path d={lines('p95_ms')} className="monitor-line"/>{points.map((p,i)=>p.observed&&p.p95_ms!=null?<circle key={p.time} cx={x(i)} cy={y(p.p95_ms)} r={3} fill="#397460"><title>{tick(p.time)} · p50 {ms(p.p50_ms)} · p95 {ms(p.p95_ms)}</title></circle>:null)}</>}
 </svg>;
}
export function RequestMonitoring({active}:{active:boolean}) {
 const [history,setHistory]=useState(false);
 const [anchor,setAnchor]=useState(()=>new Date().toISOString()),[loading,setLoading]=useState(false);
 const cursors=useRef<(Cursor|null)[]>([null]);
 const [errorCode,setErrorCode]=useState(''),[sort,setSort]=useState('ended'),[mode,setMode]=useState('services'),[minutes,setMinutes]=useState(60),[service,setService]=useState(''),[client,setClient]=useState(''),[outcome,setOutcome]=useState(''),[kind,setKind]=useState(''),[minute,setMinute]=useState(0),[offset,setOffset]=useState(0),[paused,setPaused]=useState(false);
 const [data,setData]=useState<View|null>(null),[error,setError]=useState(''),[selected,setSelected]=useState<RecordItem|null>(null);
 const stored=minutes>60,bucketMinutes=stored?(minutes===1440?60:360):1;
 const periodTime=(s:string)=>stored?new Date(s).toLocaleString('ko-KR',{month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit'}):shortTime(s);
 const refreshStored=()=>{cursors.current=[null];setOffset(0);setAnchor(new Date().toISOString());};
 const changePeriod=(value:number)=>{if((value>60)!==stored){setService('');setClient('');}setMinutes(value);setMinute(0);setAnchor(new Date().toISOString());};
 const detail=useRef<HTMLDivElement>(null),returnFocus=useRef<HTMLButtonElement|null>(null);
 useEffect(()=>{if(active)setMode('services');},[active]);
 useEffect(()=>{setOffset(0);setSelected(null);cursors.current=[null];},[minutes,service,client,outcome,kind,minute,errorCode]);
 useEffect(()=>{
  if(!active||history)return;let disposed=false,pending=false;
  setData(null);
  const refresh=async()=>{if(pending)return;pending=true;setLoading(true);try {const value=await Call.ByName(stored?'main.Service.StoredRequestMonitoring':'main.Service.RequestMonitoring',{minutes,service,client,outcome,kind,minute,offset,error:errorCode,...(stored?{until:anchor,before:cursors.current[offset/50]||undefined}:{})}) as View;if(!disposed){setData(value);setError('');}}catch{if(!disposed){setData(null);setError(stored?'저장 로그를 읽지 못했습니다. 파일 권한·손상 여부를 확인하고 새로고침하세요.':'모니터링 데이터를 읽지 못했습니다. 다음 갱신에서 다시 확인합니다.');}}finally{pending=false;if(!disposed)setLoading(false);}};
  void refresh();const id=paused||stored?undefined:window.setInterval(()=>void refresh(),1000);
  return()=>{disposed=true;if(id!==undefined)clearInterval(id);};
 },[active,history,minutes,service,client,outcome,kind,minute,offset,paused,errorCode,anchor,stored]);

 useEffect(()=>{if(selected){detail.current?.focus({preventScroll:true});detail.current?.scrollIntoView({block:'nearest',behavior:'smooth'});}},[selected?.request_id]);
 const close=()=>{setSelected(null);returnFocus.current?.focus({preventScroll:true});};
 const changeService=(id:string)=>{setService(id);setMinute(0);};
 const m=data?.metrics;
 const serviceRows=[...(data?.services??[])].sort((a,b)=>sort==='p95'?(b.p95_ms??-1)-(a.p95_ms??-1):sort==='errors'?b.errors5-a.errors5:b.ended-a.ended);
 return <section className="monitor-page" hidden={!active}>
 <div className="page-heading"><div><h2>요청 모니터링</h2><p>서비스, 운영 상태와 접속자별 요청 흐름을 확인합니다.</p></div>{!history&&<div className="monitor-view" aria-label="모니터링 보기">{[['services','서비스 중심'],['operations','운영 중심'],['users','사용자 중심']].map(([id,label])=><button key={id} aria-pressed={mode===id} onClick={()=>setMode(id)}>{label}</button>)}</div>}</div>
 <div className="monitor-view" aria-label="기록 범위"><button aria-pressed={!history} onClick={()=>setHistory(false)}>요청 현황</button><button aria-pressed={history} onClick={()=>setHistory(true)}>사용량</button></div>
 {history?<MonitoringHistory/>:<><div className="monitor-toolbar">
 <label>기간<select value={minutes} onChange={e=>{changePeriod(Number(e.target.value));}}><option value={15}>최근 15분</option><option value={60}>최근 1시간</option><option value={1440}>최근 24시간 · 저장 로그</option><option value={10080}>최근 7일 · 저장 로그</option></select></label>
 <label>서비스<select value={service} onChange={e=>changeService(e.target.value)}><option value="">전체 서비스</option>{data?.catalog?.map(s=><option key={s.id} value={s.id}>{s.prefix}</option>)}</select></label>
 <label>종료 결과<select value={outcome} onChange={e=>setOutcome(e.target.value)}><option value="">전체 결과</option>{Object.entries(outcomes).map(([key,value])=><option key={key} value={key}>{value}</option>)}</select></label>
 <label>연결 유형<select value={kind} onChange={e=>setKind(e.target.value)}><option value="">모든 유형</option><option value="http">HTTP</option><option value="sse">SSE</option><option value="websocket">WebSocket</option></select></label>
 {stored?<button className="button-secondary" disabled={loading} onClick={refreshStored}>{loading?'조회 중…':'새로고침'}</button>:<button className={`monitor-live ${paused?'paused':''}`} aria-pressed={paused} onClick={()=>setPaused(!paused)}><span/> {paused?'갱신 재개':'실시간 · 일시정지'}</button>}
 </div>
 {error&&<p className="action-feedback action-feedback-error" role="alert">{error}</p>}
 {stored&&loading&&<p role="status" className="field-help">저장된 요청을 조회하고 있습니다.</p>}
 <div className="monitor-coverage"><span>{data?`${periodTime(data.since)}–${periodTime(data.until)} · ${stored?'저장된 종료 로그':`수집 시작 ${data.collected_since?time(data.collected_since):'아직 없음'}`}`:'수집 상태 확인 중'}{!stored&&paused&&' · 화면 갱신 일시정지, 수집은 계속됩니다'}</span><span>{stored?'저장 기록 조회':data?.running?'Gateway 관측 중':'Gateway 관측 중지'}{data&&` · 조회 ${periodTime(data.now)}`}</span></div>
 {stored&&<p className="field-help">종료 로그 기준 · {bucketMinutes===60?'1시간':'6시간'} 단위 집계. 기록이 없는 구간은 수집 여부를 확인할 수 없습니다. 유입·진행 중 요청은 과거 로그로 복원하지 않습니다.</p>}
 {data?.storage_error&&<p className="monitor-warning" role="status">로그 저장 오류: {data.storage_error}</p>}
 {stored&&!!data?.dropped_events&&<p className="monitor-warning" role="status">이번 앱 실행 중 로그 저장 누락 {count(data.dropped_events)}건. 이전 실행의 누락 여부는 확인할 수 없습니다.</p>}
 {data?.incomplete&&<p className="monitor-warning" role="status">관측 누락이 있어 일부 통계·진행 중 수가 불완전할 수 있습니다. 이벤트 큐 누락 {count(data.dropped_events)}개. 누락된 이벤트 수는 요청 수와 다릅니다.</p>}
 {data?.running&&!data.supported&&<p className="monitor-warning" role="status">실행 중인 CLI가 v2 관측을 지원하지 않습니다. 앱과 CLI를 함께 다시 빌드한 뒤 게이트웨이를 재시작하세요.</p>}
 {client&&<div className="monitor-selection"><span>접속자: {client==='unknown'?'IP 미확인':client}</span><button onClick={()=>setClient('')}>접속자 선택 해제 ×</button></div>}
 {errorCode&&<div className="monitor-selection"><span>{errorNames[errorCode]}</span><button onClick={()=>setErrorCode('')}>원인 선택 해제 ×</button></div>}
 {!!minute&&<div className="monitor-selection"><span>{periodTime(new Date(minute*60000).toISOString())}부터 {bucketMinutes}분 선택</span><button onClick={()=>setMinute(0)}>시간 선택 해제 ×</button></div>}
 <div className="monitor-metrics">{[['유입 요청',!stored&&m&&data?.observed?count(m.incoming):'—',stored?'종료 로그에서 복원하지 않음':'시작 시각 기준 · 결과 필터와 무관'],['종료 요청',m&&data?.observed?count(m.ended):'—','종료 시각 기준'],['5xx 비율',m?ratio(m):'—',m?`상태 확인 ${count(m.known)}건 중 ${count(m.errors5)}건`:'상태가 확인된 종료 요청 기준'],['HTTP p95 ≈',ms(m?.p95_ms),'일반 HTTP만 · 히스토그램 근사값'],['현재 진행 중',!stored&&m?count(m.active):'—',stored?'과거 조회에서는 해당 없음':'현재 서비스·유형·접속자 기준']].map(([label,value,note])=><div key={label}><span>{label}</span><strong>{value}</strong><small>{note}</small></div>)}</div>
 {mode==='services'&&<div className="monitor-panel"><div className="monitor-panel-heading"><div><h3>서비스 비교</h3><p>서비스를 선택하면 그래프와 목록에 함께 적용됩니다.</p></div><select aria-label="서비스 정렬" value={sort} onChange={e=>setSort(e.target.value)}><option value="ended">요청량 순</option><option value="errors">5xx 순</option><option value="p95">p95 순</option></select>{service&&<button onClick={()=>changeService('')}>전체 서비스 보기</button>}</div>
 {data?.services.length?<><div className="monitor-bars">{serviceRows.map(s=><button key={s.id} onClick={()=>changeService(s.id)} aria-pressed={service===s.id}><span className="monitor-bar-label">{s.prefix}</span><span className="monitor-bar-track"><span style={{width:`${s.ended/Math.max(1,...data.services.map(v=>v.ended))*100}%`}}/></span><strong>{count(s.ended)}<small>건</small></strong></button>)}</div><div className="table-wrap"><table><thead><tr><th>공개 경로</th><th>종료 요청</th><th>4xx / 5xx</th><th>HTTP p95 ≈</th><th>현재 진행</th><th>관측 상태</th></tr></thead><tbody>{serviceRows.map(s=><tr key={s.id}><td><button className="text-button" onClick={()=>changeService(s.id)}>{s.prefix}</button></td><td>{count(s.ended)}</td><td>{s.errors4} / {s.errors5}</td><td>{ms(s.p95_ms)}</td><td>{stored?'—':s.active}</td><td>{stored?(s.last?`최근 ${periodTime(s.last)}`:'저장 기록 없음'):!data.observed?'선택 구간 관측 불가':!s.enabled?'현재 비활성 / 과거 기록':s.last?`최근 ${shortTime(s.last)} · 분 단위`:'선택 조건의 관측 요청 없음'}</td></tr>)}</tbody></table></div></>:<div className="monitor-empty">{stored?'선택한 조건의 저장 기록이 없습니다.':'게이트웨이를 실행하면 등록된 서비스와 관측 결과가 표시됩니다.'}</div>}
 </div>}
 {mode==='users'&&<div className="monitor-panel"><div className="monitor-panel-heading"><div><h3>접속자 비교 <span className="monitor-muted">{count(data?.clients.filter(c=>c.ip!=='unknown').length??0)}개 IP</span></h3><p>접속자를 선택하면 그래프와 요청 목록에 적용됩니다. IP는 사람이나 계정을 구분하지 않습니다.</p></div>{client&&<button onClick={()=>setClient('')}>전체 접속자 보기</button>}</div>
 {data?.clients.length?<><div className="monitor-bars">{data.clients.map(c=><button key={c.ip} onClick={()=>{setClient(c.ip);setMinute(0);}} aria-pressed={client===c.ip}><span className="monitor-bar-label">{c.ip==='unknown'?'IP 미확인':c.ip}</span><span className="monitor-bar-track"><span style={{width:`${c.ended/Math.max(1,...data.clients.map(v=>v.ended))*100}%`}}/></span><strong>{count(c.ended)}<small>건</small></strong></button>)}</div><div className="table-wrap"><table><thead><tr><th>접속 IP</th><th>종료 요청</th><th>4xx / 5xx</th><th>HTTP p95 ≈</th><th>현재 진행</th><th>최근 요청</th></tr></thead><tbody>{data.clients.map(c=><tr key={c.ip}><td><button className="text-button" onClick={()=>{setClient(c.ip);setMinute(0);}}>{c.ip==='unknown'?'IP 미확인':c.ip}</button></td><td>{count(c.ended)}</td><td>{count(c.errors4)} / {count(c.errors5)}</td><td>{ms(c.p95_ms)}</td><td>{stored?'—':count(c.active)}</td><td>{c.last?`최근 ${periodTime(c.last)}${stored?'':' · 분 단위'}`:'—'}</td></tr>)}</tbody></table></div></>:<div className="monitor-empty">접속 요청이 관측되면 IP별 현황이 표시됩니다.</div>}<p className="field-help">Gateway에 직접 연결한 상대 IP를 표시합니다. VPN·공유기·프록시 뒤에서는 여러 사람이 같은 IP로 보일 수 있습니다. {stored?'선택한 기간의 저장 로그를 조회합니다.':'최근 1시간 동안 메모리에 보관하며 앱 종료 시 삭제됩니다.'}</p></div>}
 <div className="monitor-chart-grid"><div className="monitor-panel"><div className="monitor-panel-heading"><div><h3>{service?data?.catalog?.find(s=>s.id===service)?.prefix+' · ':''}요청 추이</h3><p>{stored?`${bucketMinutes===60?'시간별':'6시간별'} 저장 요청 · 막대를 선택해 구간 조회`:mode==='operations'?'분당 종료 상태 구성 · 적색 5xx / 황색 4xx / 녹색 그 외':'분당 요청 수 · 막대를 선택해 해당 시간 조회'}</p></div><span className="monitor-legend">{mode==='operations'?'종료: 5xx · 4xx · 그 외':stored?'저장된 종료 요청':<><i/> 유입 <i/> 종료</>}</span></div><Trend points={data?.points??[]} composition={mode==='operations'} stored={stored} choose={setMinute}/></div>
 <div className="monitor-panel"><div className="monitor-panel-heading"><div><h3>일반 HTTP 지연</h3><p>밀리초 · 종료 시각 기준 · SSE / WebSocket 제외</p></div><span className="monitor-legend">p50 / p95 ≈</span></div><Trend points={data?.points??[]} latency stored={stored} choose={setMinute}/></div></div>
 {mode==='operations'&&<div className="monitor-panel"><div className="monitor-panel-heading"><div><h3>실패·취소 분류</h3><p>상태 코드와 별도로 구분한 결과 · 선택하면 요청 목록을 좁힙니다.</p></div></div><div className="monitor-errors">{data?.errors.length?data.errors.map(e=><button key={e.code} onClick={()=>{setErrorCode(e.code);setOutcome('');}}>{errorNames[e.code]??'분류 불가'}<strong>{count(e.count)}</strong></button>):<p>선택한 범위에서 관측된 실패·취소가 없습니다.</p>}</div><p className="field-help">회색 구간은 수집 신호가 없거나 누락된 구간입니다. 빈 구간을 요청 0건이나 정상 상태로 판단하지 않습니다. {!stored&&<>현재 전체 진행 중: {data?.current_active??'—'}건.</>}</p></div>}
 <div className="monitor-panel"><div className="monitor-panel-heading"><div><h3>요청 목록 <span className="monitor-muted">{data?count(data.detail_count):'—'}</span></h3><p>{stored?'저장된 종료 요청 · 최신순 · 선택 기간 전체 조회':'종료된 요청 · 최신순 · 최근 1시간, 상세 최대 5,000건 · 앱 종료 시 사라집니다.'}</p></div><span className="monitor-muted">50건씩 조회</span></div>
 {data?.detail_limited&&<p className="monitor-warning">상세 캐시 한도로 오래된 요청은 목록에서 제외되었습니다. 집계 그래프와 목록의 보존 범위가 다릅니다.</p>}
 {data?.records.length?<div className="table-wrap"><table className="monitor-requests"><thead><tr><th>종료 시각</th><th>서비스 / 요청</th><th>접속 IP</th><th>유형</th><th>HTTP</th><th>결과</th><th>소요 시간</th></tr></thead><tbody>{data.records.map(r=><tr key={r.run_id+r.request_id} className={selected?.request_id===r.request_id?'selected':''}><td>{stored?periodTime(r.time):time(r.time)}</td><td><button onClick={e=>{returnFocus.current=e.currentTarget;setSelected(r);}} aria-expanded={selected?.request_id===r.request_id}>{r.prefix}<small>{r.method} · {r.request_id.slice(0,12)}</small></button></td><td>{r.client_ip||'미확인'}</td><td>{kindName(r.kind)}</td><td>{r.status||'—'}<small>{r.status_source==='upstream'?'업스트림':r.status_source==='gateway'?'Gateway':'출처 미기록'}</small></td><td><span className={`monitor-outcome ${r.outcome}`}>{outcomes[r.outcome]??r.outcome}</span>{r.error_code&&<small>{errorNames[r.error_code]??'분류 불가'}</small>}</td><td>{r.error_code==='observation_gap'?'미확인':ms(r.duration_ns/1e6)}</td></tr>)}</tbody></table></div>:<div className="monitor-empty"><strong>선택한 조건의 종료 요청이 없습니다.</strong><p>{stored?'기간과 필터를 확인하세요. 기록이 없는 구간의 수집 여부는 확인할 수 없습니다.':'실제 서비스 요청이 종료되면 표시됩니다. 관측 공백과 요청 0건은 그래프에서 구분됩니다.'}</p></div>}
 {selected&&<div className="monitor-detail" ref={detail} tabIndex={-1} onKeyDown={e=>{if(e.key==='Escape'){e.stopPropagation();close();}}} role="region" aria-label="선택 요청 상세"><div className="monitor-panel-heading"><h3>{selected.prefix} · 요청 상세</h3><button onClick={close}>닫기 ×</button></div><dl>{[['접속 IP',selected.client_ip||'미확인'],['요청 ID',selected.request_id],['실행 ID',selected.run_id],['실행 설정 버전',selected.config_version||'미기록'],['시작 → 종료',`${selected.started_at&&!selected.started_at.startsWith('0001')?(stored?periodTime(selected.started_at):time(selected.started_at)):'미기록'} → ${stored?periodTime(selected.time):time(selected.time)}`],['HTTP 상태 / 출처',`${selected.status||'미확인'} / ${selected.status_source==='upstream'?'업스트림':selected.status_source==='gateway'?'Gateway':'출처 미기록'}`],['결과',`${outcomes[selected.outcome]}${selected.error_code?' · '+errorNames[selected.error_code]:''}`],['실패 단계',stages[selected.error_stage]??'—'],['TCP 연결',ms(selected.connect_ns==null?null:selected.connect_ns/1e6)],['TLS 협상',ms(selected.tls_ns==null?null:selected.tls_ns/1e6)],['업스트림 첫 응답',ms(selected.upstream_ttfb_ns==null?null:selected.upstream_ttfb_ns/1e6)],['총 소요 시간',selected.error_code==='observation_gap'?'미확인':ms(selected.duration_ns/1e6)]].map(([key,value])=><div key={key}><dt>{key}</dt><dd>{value}</dd></div>)}</dl><p className="field-help">— 는 미측정 또는 해당 없음입니다. 첫 응답 시간은 업스트림 요청 시작 기준이며 첫 토큰 시간이 아닙니다. 요청 URL·본문·인증 정보는 수집하지 않습니다.</p></div>}
 <div className="monitor-pagination"><button disabled={loading||!offset} onClick={()=>setOffset(Math.max(0,offset-50))}>이전</button><span>{data?.detail_count?`${offset+1}–${Math.min(offset+50,data.detail_count)} / ${count(data.detail_count)}`:'0건'}</span><button disabled={loading||!data||(stored?!data.next_cursor:offset+50>=data.detail_count)} onClick={()=>{if(stored&&data?.next_cursor)cursors.current[offset/50+1]=data.next_cursor;setOffset(offset+50);}}>다음</button></div>
 </div><p className="field-help monitor-footnote">{stored?'24시간·7일은 저장된 종료 로그 조회입니다. 새로고침하면 조회 기준 시각이 갱신됩니다.':'최근 15분·1시간은 메모리 관측입니다. 화면 일시정지는 수집을 멈추지 않습니다.'}</p></>}
 </section>;
}

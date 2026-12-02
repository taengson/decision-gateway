import {useEffect,useMemo,useState} from 'react';
import {Call} from '@wailsio/runtime';
import './monitoring-history.css';

type Hour={hour:string;ended:number;known:number;errors4:number;errors5:number;histogram:number[]};
type Status={enabled:boolean;dropped:number;error?:string;path?:string};
type Result={hours:Hour[];status:Status};
type Unit='day'|'week'|'month';
const utcDate=()=>new Date().toISOString().slice(0,10);
const sum=(values:number[])=>values.reduce((a,b)=>a+b,0);
function percentile(histogram:number[],p:number){const total=sum(histogram);if(!total)return null;let count=0;for(let i=0;i<histogram.length;i++){count+=histogram[i];if(count>=Math.ceil(total*p))return i===95?null:(i===0?.1:.1*Math.pow(1.2,i));}return null;}
function TrafficChart({hours,unit}:{hours:Hour[];unit:Unit}){
 const width=840,height=180,left=42,right=12,top=15,bottom=30,w=width-left-right,h=height-top-bottom,max=Math.max(1,...hours.map(x=>x.ended));
 const step=w/Math.max(1,hours.length);
 return <svg className="monitor-trend history-chart" viewBox={`0 0 ${width} ${height}`} role="img" aria-label={`${unit==='day'?'시간':'날짜'}별 종료 요청 및 4xx, 5xx 건수`}>
 {[0,.5,1].map(v=><g key={v}><line x1={left} x2={width-right} y1={top+h-h*v} y2={top+h-h*v} className="monitor-grid"/><text x={left-6} y={top+h-h*v+4} textAnchor="end">{Math.round(max*v)}</text></g>)}
 {hours.map((point,i)=>{const x=left+i*step+step*.2,bar=step*.6,scale=h/max,other=Math.max(0,point.ended-point.errors4-point.errors5),label=unit==='day'?point.hour.slice(11,13)+'시':point.hour.slice(5,10);return <g key={point.hour}><title>{label} · 종료 {point.ended}건 · 4xx {point.errors4}건 · 5xx {point.errors5}건</title><rect x={x} y={top+h-point.ended*scale} width={bar} height={other*scale} fill="#4b8068"/><rect x={x} y={top+h-(point.errors4+point.errors5)*scale} width={bar} height={point.errors4*scale} fill="#c7a66e"/><rect x={x} y={top+h-point.errors5*scale} width={bar} height={point.errors5*scale} fill="#bd7566"/>{(i===0||i===hours.length-1||i===Math.floor(hours.length/2))&&<text x={x+bar/2} y={height-7} textAnchor="middle">{label}</text>}</g>;})}
 </svg>;
}
export function MonitoringHistory(){
 const [unit,setUnit]=useState<Unit>('day'),[date,setDate]=useState(utcDate()),[data,setData]=useState<Result|null>(null),[error,setError]=useState(''),[loading,setLoading]=useState(false),[opening,setOpening]=useState(false);
 const range=useMemo(()=>{const base=new Date(date+'T00:00:00Z');if(Number.isNaN(base.valueOf()))return null;let end:Date;if(unit==='week'){base.setUTCDate(base.getUTCDate()-((base.getUTCDay()+6)%7));end=new Date(base);end.setUTCDate(end.getUTCDate()+7);}else if(unit==='month'){base.setUTCDate(1);end=new Date(base);end.setUTCMonth(end.getUTCMonth()+1);}else{end=new Date(base);end.setUTCDate(end.getUTCDate()+1);}return {start:base.toISOString(),hours:(end.valueOf()-base.valueOf())/3600000};},[unit,date]);
 useEffect(()=>{if(!range)return;let live=true;setLoading(true);setError('');setData(null);Call.ByName('main.Service.MonitoringHistory',range).then(v=>{if(live)setData(v as Result);}).catch(e=>{if(live)setError(String(e).replace(/^(RuntimeError|Error):\s*/,''));}).finally(()=>{if(live)setLoading(false);});return()=>{live=false;};},[range]);
 const grouped=useMemo(()=>{const list=data?.hours||[];if(unit==='day')return list;const days=new Map<string,Hour>();for(const hour of list){const key=hour.hour.slice(0,10);const old=days.get(key);if(!old)days.set(key,{...hour,histogram:[...hour.histogram]});else{old.ended+=hour.ended;old.known+=hour.known;old.errors4+=hour.errors4;old.errors5+=hour.errors5;old.histogram=old.histogram.map((v,i)=>v+(hour.histogram[i]||0));}}return [...days.values()];},[data,unit]);
 const total=useMemo(()=>{const hours=data?.hours||[];const histogram=Array(96).fill(0);hours.forEach(h=>h.histogram.forEach((v,i)=>histogram[i]+=v));return {ended:sum(hours.map(h=>h.ended)),errors4:sum(hours.map(h=>h.errors4)),errors5:sum(hours.map(h=>h.errors5)),p95:percentile(histogram,.95)};},[data]);
 const openFolder=async()=>{setOpening(true);try{await Call.ByName('main.Service.OpenHistoryFolder');}catch(e){setError(String(e).replace(/^(RuntimeError|Error):\s*/,''));}finally{setOpening(false);}};
 return <div className="monitor-panel history-panel"><div className="monitor-panel-heading"><div><h3>지난 기록</h3><p>저장된 요청을 일·주·월 단위로 살펴봅니다. 기준 시간은 UTC입니다.</p></div></div>
 <div className="monitor-toolbar"><label>조회 단위<select value={unit} onChange={e=>setUnit(e.target.value as Unit)}><option value="day">일</option><option value="week">주</option><option value="month">월</option></select></label><label>기준 날짜<input type="date" value={date} onChange={e=>setDate(e.target.value)}/></label></div>
 {loading&&<p role="status">기록을 불러오는 중입니다.</p>}{error&&<p className="error" role="alert">{error}</p>}
 {data&&!loading&&<><div className="history-metrics"><div><span>종료 요청</span><strong>{total.ended.toLocaleString()}<small>건</small></strong></div><div><span>4xx</span><strong>{total.errors4.toLocaleString()}<small>건</small></strong></div><div><span>5xx</span><strong>{total.errors5.toLocaleString()}<small>건</small></strong></div><div><span>HTTP p95 ≈</span><strong>{total.p95==null?'—':total.p95>=1000?`${(total.p95/1000).toFixed(2)} s`:`${total.p95.toFixed(1)} ms`}</strong></div></div>
 <div className="history-chart-heading"><div><h3>요청 추이</h3><p>{unit==='day'?'시간별':'날짜별'} 종료 요청 · 녹색 그 외 · 노랑 4xx · 빨강 5xx</p></div></div><TrafficChart hours={grouped} unit={unit}/>
 {!total.ended&&<p className="history-empty">선택한 기간에 저장된 요청이 없습니다.</p>}
 <p className="field-help">기록이 없는 구간은 수집 여부를 확인할 수 없습니다. p95는 일반 HTTP 요청의 히스토그램 근사값입니다.</p>
 <div className="history-file"><div><strong>상세 로그</strong><p>날짜별 폴더의 <code>requests-시간.jsonl</code> 파일에서 개별 요청을 확인하세요. 파일명과 시간은 UTC 기준입니다.</p><code className="history-path">{data.status.path||'저장 위치를 확인할 수 없습니다.'}</code></div><button type="button" className="button-secondary" disabled={!data.status.enabled||opening} onClick={()=>void openFolder()}>{opening?'여는 중…':'로그 폴더 열기'}</button></div>
 {(data.status.error||data.status.dropped>0)&&<p className="monitor-warning" role="alert">저장 누락 {data.status.dropped}건{data.status.error?` · ${data.status.error}`:''}</p>}</>}
 </div>;
}

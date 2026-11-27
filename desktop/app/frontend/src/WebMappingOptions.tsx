import type {Mapping} from './configTypes';
import {MappingCheck} from './MappingCheck';
import {WebHostOptions} from './WebHostOptions';

type Props={mapping:Mapping;rootOwner?:{prefix:string;index:number};gatewayHTTPS:boolean;disabled:boolean;onChange:(m:Mapping)=>void;onShowOwner:(index:number)=>void;entryError?:string;index:number;gatewayListen:string;publicOrigin?:string;hostError?:string};
export function WebMappingOptions({mapping:m,rootOwner,gatewayHTTPS,disabled,onChange,onShowOwner,entryError,index,gatewayListen,publicOrigin,hostError}:Props) {
 let proposal:{target_url:string;entry_path:string}|null=null;
 try {const u=new URL(m.target_url);if(!m.entry_path&&/\.(jsp|jspx|asp|aspx|php|html?)$/i.test(u.pathname)&&!u.search&&!u.hash&&!u.username&&!u.password)proposal={target_url:u.origin,entry_path:u.pathname};}catch{}
 return <>
 <WebHostOptions mapping={m} index={index} gatewayListen={gatewayListen} gatewayHTTPS={gatewayHTTPS} publicOrigin={publicOrigin} error={hostError} onChange={onChange}/>
 <div className="web-entry-settings"><label>시작 페이지 <span className="optional-label">선택</span><input id={`mapping-entry-${index}`} placeholder="예: /frame_sk.jsp 또는 /Logon.aspx" value={m.entry_path??''} aria-invalid={!!entryError} aria-describedby={entryError?`mapping-entry-error-${index}`:undefined} onChange={e=>onChange({...m,entry_path:e.target.value})}/>{entryError&&<span className="mapping-field-error" id={`mapping-entry-error-${index}`} role="alert">{entryError}</span>}</label><p className="field-help">대상 URL은 중계할 기준 주소입니다. 시작 페이지를 지정하면 공개 경로 접속 시 해당 문서로 이동하며 리소스는 기준 주소에서 중계합니다.</p>
 {proposal&&<div className="entry-proposal"><strong>시작 페이지로 보이는 주소입니다</strong><p>기준 주소: {proposal.target_url}<br/>시작 페이지: {proposal.entry_path}</p><button type="button" className="button-secondary" onClick={()=>onChange({...m,...proposal})}>시작 페이지 분리</button><p className="field-help">버튼을 누르면 편집값에만 반영합니다. 저장·실행 적용은 별도입니다.</p></div>}</div>
 <div className="web-root-setting"><label>Gateway 기본 웹앱(루트)<select value={m.web_root?'on':'off'} onChange={e=>onChange({...m,web_root:e.target.value==='on'})}><option value="off">사용 안 함</option><option value="on" disabled={!m.web_root&&!!rootOwner}>사용</option></select></label><p className="field-help">대표 Gateway 주소의 / 및 미등록 경로를 받을 기본 웹앱을 선택합니다. 전용 호스트를 지정한 서비스들은 이 선택과 관계없이 각자의 루트를 사용합니다. HTTP·HTTPS 모두 가능하며 한 서비스만 선택할 수 있습니다. 등록된 다른 공개 경로가 우선합니다.</p>{rootOwner&&!m.web_root&&<div className="root-occupied"><p><strong>{rootOwner.prefix}</strong>이(가) Gateway 루트를 사용 중입니다. 다른 서비스로 전환하면 현재 기본 웹앱의 접속 방식도 바뀝니다.</p><button type="button" className="text-button" onClick={()=>onShowOwner(rootOwner.index)}>사용 중인 서비스 보기 →</button></div>}{m.active===false&&m.web_root&&<p className="field-help">비활성 상태에서도 루트 선택은 예약됩니다. 활성화하거나 이 선택을 해제하세요.</p>}</div>
 <MappingCheck mapping={m} gatewayHTTPS={gatewayHTTPS} rootOwner={rootOwner?.prefix} disabled={disabled} onChooseRoot={()=>onChange({...m,web_root:true})}/>
 </>;
}

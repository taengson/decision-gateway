import { useEffect, useId, useState, type InputHTMLAttributes } from 'react';
import { Call } from '@wailsio/runtime';

export type VaultState = {exists:boolean; unlocked:boolean; failures:number; retry_at:string; reset_allowed:boolean};
const call = <T,>(method:string,...args:unknown[]):Promise<T> => Call.ByName(`main.Service.${method}`,...args);

export function PasswordInput({label,...props}:InputHTMLAttributes<HTMLInputElement> & {label:string}) {
  const id=useId();
  const [visible,setVisible]=useState(false);
  useEffect(()=>{if(!props.value || props.disabled)setVisible(false);},[props.value,props.disabled]);
  useEffect(()=>{
    const hide=()=>setVisible(false);
    window.addEventListener('blur',hide);
    return ()=>window.removeEventListener('blur',hide);
  },[]);
  return <div className="vault-password-field"><label htmlFor={id}>{label}</label><div className="vault-password-entry">
    <input {...props} id={id} type={visible ? 'text' : 'password'}/>
    <button type="button" className="vault-password-toggle" disabled={props.disabled} aria-label={`${label} ${visible ? '숨기기' : '표시'}`} title={visible ? '비밀번호 숨기기' : '비밀번호 표시'} aria-pressed={visible} onMouseDown={event=>event.preventDefault()} onClick={()=>setVisible(current=>!current)}>
      <svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M2 12s3.6-7 10-7 10 7 10 7-3.6 7-10 7S2 12 2 12Z"/><circle cx="12" cy="12" r="3"/>{visible && <path d="m3 3 18 18"/>}</svg>
    </button>
  </div></div>;
}

type Props = {revision:number; disabled:boolean; onSessionChange:(unlocked:boolean)=>void; onReset:()=>Promise<void>; compact?:boolean; onManage?:()=>void};
export function VaultPanel({revision,disabled,onSessionChange,onReset,compact=false,onManage}:Props) {
  const [vault,setVault] = useState<VaultState|null>(null);
  const [password,setPassword] = useState(''), [next,setNext] = useState(''), [repeat,setRepeat] = useState('');
  const [changing,setChanging] = useState(false), [resetting,setResetting] = useState(false), [confirmation,setConfirmation] = useState('');
  const [pending,setPending] = useState(false), [error,setError] = useState(''), [notice,setNotice] = useState(''), [now,setNow] = useState(Date.now());
  const load = async () => { const state=await call<VaultState>('VaultState'); setVault(state); onSessionChange(state.unlocked); };
  useEffect(()=>{void load().catch(()=>setError('보관함 상태를 읽지 못했습니다.'));const timer=setInterval(()=>setNow(Date.now()),1000);return ()=>clearInterval(timer);},[revision]);
  const clearInputs = () => {setPassword('');setNext('');setRepeat('');setConfirmation('');};
  const action = async (fn:()=>Promise<unknown>,message:string) => {
    if(pending || disabled)return;
    setPending(true);setError('');setNotice('');
    try {await fn();setNotice(message);} catch(e){setError(String(e));}
    finally {clearInputs();try{await load();}catch{setError('보관함 상태를 읽지 못했습니다. 다시 시도하기 전에 앱을 다시 여세요.');setVault(null);onSessionChange(false);}setPending(false);}
  };
  const wait = vault ? Math.max(0,Math.ceil((Date.parse(vault.retry_at)-now)/1000)) : 0;
  const blocked = disabled || pending;
  if(compact) return <div className="vault-panel" aria-labelledby="overview-vault-title">
    <div className="vault-heading"><div><h3 id="overview-vault-title">API 키 보관함</h3><p>{!vault ? '보관함 상태 확인 중' : !vault.exists ? '아직 보관함이 없습니다. API 키가 필요한 경우 보관함을 만드세요.' : vault.unlocked ? '잠금 해제됨 · API 키를 사용하는 설정으로 시작할 수 있습니다.' : '잠김 · 저장된 API 키를 사용하는 설정을 시작하거나 재시작하려면 잠금을 해제하세요.'}</p></div><button type="button" className="button-secondary" onClick={onManage}>보관함 관리</button></div>
    {error && <p role="alert" className="error">{error}</p>}{notice && <p role="status">{notice}</p>}
    {vault?.exists && !vault.unlocked && <><form onSubmit={e=>{e.preventDefault();if(wait>0)return;void action(()=>call('UnlockVault',password),'보관함 잠금을 해제했습니다.');}}><div className="vault-fields"><PasswordInput label="보관함 비밀번호" autoComplete="current-password" maxLength={1024} required disabled={blocked || wait>0} value={password} onChange={e=>setPassword(e.target.value)}/><button type="submit" disabled={blocked || wait>0}>잠금 해제</button></div></form>{vault.failures>0 && <p role="status">연속 실패 {vault.failures >= 10 ? '10회 이상' : `${vault.failures}회`}{wait>0 ? ` · ${wait}초 후 다시 입력할 수 있습니다.` : ' · 다시 입력할 수 있습니다.'} 자동으로 삭제되지 않습니다.</p>}{vault.reset_allowed && <p>비밀번호를 잊으셨다면 보관함 관리에서 초기화할 수 있습니다.</p>}</>}
  </div>;
  return <div className="vault-panel" aria-labelledby="vault-title">
    <div className="vault-heading"><div><h3 id="vault-title">보관함 잠금 관리</h3><p>{vault ? !vault.exists ? '새 비밀번호로 암호화 보관함을 만드세요.' : vault.unlocked ? '잠금 해제됨 · 직접 잠그거나 앱을 종료할 때까지 사용할 수 있습니다.' : '잠김 · API 키를 사용하려면 비밀번호를 입력하세요.' : '보관함 상태 확인 중'}</p></div>
      {vault?.unlocked && <button className="button-secondary" disabled={blocked} onClick={()=>void action(async()=>{await call('LockVault');setChanging(false);},'보관함을 잠갔습니다. 실행 중인 Gateway는 계속 동작합니다. 다시 시작하려면 잠금을 해제하세요.')}>보관함 잠금</button>}
    </div>
    {error && <p role="alert" className="error">{error}</p>}{notice && <p role="status">{notice}</p>}
    {vault && !vault.exists && <form onSubmit={e=>{e.preventDefault();if(password!==repeat){setError('비밀번호가 일치하지 않습니다.');return;}void action(()=>call('CreateVault',password),'보관함을 만들었습니다. 아래에서 서비스별 API 키를 등록하세요.');}}>
      <div className="vault-fields"><PasswordInput label="새 보관함 비밀번호" autoComplete="new-password" minLength={8} maxLength={1024} required disabled={blocked} value={password} onChange={e=>setPassword(e.target.value)}/><PasswordInput label="새 비밀번호 확인" autoComplete="new-password" required disabled={blocked} value={repeat} onChange={e=>setRepeat(e.target.value)}/><button disabled={blocked} type="submit">보관함 만들기</button></div>
      <p className="field-help">최소 8자이며, 가능하면 더 긴 고유한 암호문구를 사용하세요. 비밀번호는 앱에 저장하지 않으며, 분실하면 보관함을 초기화하고 API 키를 다시 입력해야 합니다.</p>
    </form>}
    {vault?.exists && !vault.unlocked && <>
      <form onSubmit={e=>{e.preventDefault();if(wait>0)return;void action(()=>call('UnlockVault',password),'보관함 잠금을 해제했습니다.');}}><div className="vault-fields"><PasswordInput label="보관함 비밀번호" autoComplete="current-password" maxLength={1024} required disabled={blocked || wait>0} value={password} onChange={e=>setPassword(e.target.value)}/><button type="submit" disabled={blocked || wait>0}>잠금 해제</button></div></form>
      {vault.failures>0 && <p role="status">연속 실패 {vault.failures >= 10 ? '10회 이상' : `${vault.failures}회`}{wait>0 ? ` · ${wait}초 후 다시 입력할 수 있습니다.` : ' · 다시 입력할 수 있습니다.'} 자동으로 삭제되지 않습니다.</p>}
      {vault.reset_allowed && <div className="vault-reset"><strong>비밀번호를 잊으셨나요?</strong><p>보관함 초기화 선택 → 삭제 확인 → 기존 보관함 삭제 → 새 비밀번호 생성 → API 키 재입력</p><p>기존 보관함과 저장된 키는 복구할 수 없습니다. 서비스 주소·경로는 유지하며, 실행 중인 Gateway는 중지합니다. 서버에서 발급된 API 키 자체는 폐기되지 않습니다.</p>
        {!resetting ? <button className="button-danger" disabled={blocked} onClick={()=>setResetting(true)}>보관함 초기화</button> : <div><label>삭제하려면 ‘보관함 삭제’를 입력하세요<input value={confirmation} autoComplete="off" disabled={blocked} onChange={e=>setConfirmation(e.target.value)}/></label><div className="actions"><button className="button-secondary" disabled={blocked} onClick={()=>{setResetting(false);setConfirmation('');}}>취소</button><button className="button-danger" disabled={blocked || confirmation!=='보관함 삭제'} onClick={()=>void action(async()=>{await call('ResetVault',confirmation);setResetting(false);await onReset();},'기존 보관함을 삭제했습니다. 새 비밀번호로 보관함을 만들고 아래에서 API 키를 다시 입력하세요.')}>보관함 삭제 확인</button></div></div>}
      </div>}
    </>}
    {vault?.unlocked && <><button className="text-button" disabled={blocked} aria-expanded={changing} onClick={()=>{clearInputs();setChanging(!changing);}}>보관함 비밀번호 변경</button>
      {changing && <form onSubmit={e=>{e.preventDefault();if(next!==repeat){setError('새 비밀번호가 일치하지 않습니다.');return;}void action(async()=>{await call('ChangeVaultPassword',password,next);setChanging(false);},'비밀번호를 변경했습니다. 별도로 복사한 과거 보관함은 이전 비밀번호로 열립니다.');}}>
        <div className="vault-fields"><PasswordInput label="현재 비밀번호" autoComplete="current-password" required maxLength={1024} disabled={blocked || wait>0} value={password} onChange={e=>setPassword(e.target.value)}/><PasswordInput label="변경할 비밀번호" autoComplete="new-password" required minLength={8} maxLength={1024} disabled={blocked} value={next} onChange={e=>setNext(e.target.value)}/><PasswordInput label="변경할 비밀번호 확인" autoComplete="new-password" required disabled={blocked} value={repeat} onChange={e=>setRepeat(e.target.value)}/></div><button type="submit" disabled={blocked || wait>0}>비밀번호 변경 확인</button>{wait>0 && <p role="status">{wait}초 후 다시 입력할 수 있습니다.</p>}
      </form>}
    </>}
  </div>;
}

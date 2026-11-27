import { useEffect, useRef, useState } from 'react';
import { Call } from '@wailsio/runtime';
import { PasswordInput, type VaultState } from './VaultPanel';

const call = <T,>(method:string,...args:unknown[]):Promise<T> => Call.ByName(`main.Service.${method}`,...args);
type Props = {keyRef?:string; unlocked:boolean; active:boolean; disabled:boolean; onAuthAttempt:()=>void};

export function ApiKeyReveal({keyRef,unlocked,active,disabled,onAuthAttempt}:Props) {
  const [open,setOpen]=useState(false), [password,setPassword]=useState(''), [secret,setSecret]=useState('');
  const [pending,setPending]=useState(false), [error,setError]=useState('');
  const [vault,setVault]=useState<VaultState|null>(null), [expires,setExpires]=useState(0), [now,setNow]=useState(Date.now());
  const generation=useRef(0), requesting=useRef(false);
  const hide = () => {generation.current++;setSecret('');setPassword('');setExpires(0);setOpen(false);setError('');};
  useEffect(()=>{
    const onHidden=()=>{if(document.hidden)hide();};
    window.addEventListener('blur',hide);document.addEventListener('visibilitychange',onHidden);
    return ()=>{generation.current++;window.removeEventListener('blur',hide);document.removeEventListener('visibilitychange',onHidden);};
  },[]);
  useEffect(()=>{hide();},[keyRef,unlocked,active]);
  useEffect(()=>{
    if(!open && !expires)return;
    const timer=setInterval(()=>setNow(Date.now()),250);
    return ()=>clearInterval(timer);
  },[open,expires]);
  useEffect(()=>{
    if(!expires)return;
    const timer=setTimeout(hide,Math.max(0,expires-Date.now()));
    return ()=>clearTimeout(timer);
  },[expires]);
  const wait=vault ? Math.max(0,Math.ceil((Date.parse(vault.retry_at)-now)/1000)) : 0;
  const begin = async () => {
    if(disabled || pending || !unlocked || !active || !keyRef)return;
    hide();const token=generation.current;
    setPending(true);
    try {const state=await call<VaultState>('VaultState');if(token!==generation.current)return;setVault(state);setNow(Date.now());setOpen(true);}
    catch{if(token===generation.current)setError('보관함 상태를 읽지 못했습니다.');}
    finally{setPending(false);}
  };
  const reveal = async () => {
    if(requesting.current || disabled || !keyRef || !unlocked || !active || wait>0)return;
    requesting.current=true;setPending(true);setError('');setSecret('');
    const token=generation.current;
    const supplied=password;setPassword('');
    try {
      const value=await call<string>('RevealAPIKey',keyRef,supplied);
      if(token!==generation.current)return;
      const time=Date.now();setNow(time);setSecret(value);setExpires(time+30000);setOpen(false);
    } catch(e){if(token===generation.current)setError(String(e));}
    finally {
      try {const state=await call<VaultState>('VaultState');if(token===generation.current)setVault(state);}
      catch {if(token===generation.current){hide();setError('보관함 상태를 확인하지 못해 키를 숨겼습니다.');}}
      requesting.current=false;setPending(false);onAuthAttempt();
    }
  };
  if(!keyRef)return null;
  return <div className="api-key-reveal">
    {!secret && !open && <div className="vault-password-entry"><input aria-label="저장된 API 키" type="password" value="" placeholder="••••••••••••" readOnly disabled={!unlocked} autoComplete="off"/><button type="button" className="vault-password-toggle" disabled={disabled || pending || !unlocked || !active} aria-label="저장된 API 키 확인" title="재인증 후 키 표시" onClick={()=>void begin()}><svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M2 12s3.6-7 10-7 10 7 10 7-3.6 7-10 7S2 12 2 12Z"/><circle cx="12" cy="12" r="3"/></svg></button></div>}
    {open && unlocked && active && <form className="key-reauth" onSubmit={event=>{event.preventDefault();void reveal();}}>
      <p>저장된 키를 확인하려면 보관함 비밀번호를 다시 입력하세요. 인증 후 30초 동안 표시합니다.</p>
      <PasswordInput label="보관함 비밀번호로 재인증" autoComplete="current-password" autoFocus required maxLength={1024} disabled={pending || wait>0 || disabled} value={password} onChange={event=>setPassword(event.target.value)}/>
      {wait>0 && <p role="status">{wait}초 후 다시 입력할 수 있습니다. 보관함 잠금 해제와 같은 재시도 제한이 적용됩니다.</p>}
      <div className="actions"><button type="button" className="button-secondary" onClick={hide}>취소</button><button type="submit" disabled={pending || disabled || wait>0 || !password}>인증하고 키 표시</button></div>
    </form>}
    {secret && unlocked && active && <div className="revealed-key">
      <div className="vault-password-entry"><input aria-label="저장된 API 키" type="text" value={secret} readOnly autoComplete="off" spellCheck={false}/><button type="button" className="vault-password-toggle" aria-label="저장된 API 키 숨기기" title="키 숨기기" onClick={hide}><svg width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.7" strokeLinecap="round" strokeLinejoin="round" aria-hidden="true"><path d="M2 12s3.6-7 10-7 10 7 10 7-3.6 7-10 7S2 12 2 12Z"/><circle cx="12" cy="12" r="3"/><path d="m3 3 18 18"/></svg></button></div>
      <p role="status">{Math.max(0,Math.ceil((expires-now)/1000))}초 후 자동으로 숨깁니다. 화면을 떠나면 즉시 숨깁니다.</p>
    </div>}
    {error && <p role="alert" className="error">{error}</p>}
  </div>;
}

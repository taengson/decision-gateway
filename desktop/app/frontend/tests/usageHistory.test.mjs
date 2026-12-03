import {test} from 'node:test';
import assert from 'node:assert/strict';
import {normalizeNetwork,readNetworks,usageRange,groupUsage,usageTotals,serviceColor} from '../src/usageHistory.ts';
test('network groups normalize host bits and reject invalid ranges',()=>{
 assert.equal(normalizeNetwork('192.168.10.71/24'),'192.168.10.0/24');
 assert.equal(normalizeNetwork('10.1.2.3/0'),'0.0.0.0/0');
 assert.equal(normalizeNetwork('10.1.2.3/32'),'10.1.2.3/32');
 for(const value of ['256.1.1.1/24','10.0.0.0/33','10.0.0.1','10.0.0.0/-1',''])assert.equal(normalizeNetwork(value),null);
 assert.deepEqual(readNetworks('{broken'),[]);
 assert.deepEqual(readNetworks(JSON.stringify([{name:'Office',cidr:'10.1.2.3/24'},{name:'Duplicate',cidr:'10.1.2.0/24'},{name:'',cidr:'10.0.0.0/8'}])),[{name:'Office',cidr:'10.1.2.0/24'}]);
});
test('usage ranges respect week, leap month and UTC boundaries',()=>{
 assert.deepEqual(usageRange('2026-12-06','week'),{start:'2026-11-30T00:00:00.000Z',hours:168});
 assert.equal(usageRange('2024-02-29','month').hours,696);
 assert.equal(usageRange('2026-12-31','month').hours,744);
 assert.equal(usageRange('2026-02-30','day'),null);
 assert.equal(usageRange('','day'),null);
});
test('daily aggregation and selected service totals preserve counts without mutating data',()=>{
 const hours=[{hour:'2026-12-02T22:00:00Z',services:{'/web':3,'/api':2}},{hour:'2026-12-02T23:00:00Z',services:{'/web':4}},{hour:'2026-12-03T00:00:00Z',services:{'/api':5}}];
 const before=JSON.stringify(hours),days=groupUsage(hours,'week');
 assert.deepEqual(days,[{hour:'2026-12-02T00:00:00Z',services:{'/web':7,'/api':2}},{hour:'2026-12-03T00:00:00Z',services:{'/api':5}}]);
 assert.deepEqual(usageTotals(days),[['/api',7],['/web',7]]);
 const selected=usageTotals(days).filter(([service])=>service!=='/api');assert.equal(selected.reduce((n,[,count])=>n+count,0),7);
 assert.equal(JSON.stringify(hours),before);
 assert.equal(serviceColor('/web'),serviceColor('/web'));
});
test('usage labels keep service names concise and gateway requests out of service counts',async()=>{
 const {usageServiceLabel,isUsageService,usageColors,usageAxisMaximum}=await import('../src/usageHistory.ts');
 assert.equal(usageServiceLabel('/web/confluence','/web/confluence'),'Confluence');
 assert.equal(usageServiceLabel('/web/groupware'),'그룹웨어');
 assert.equal(usageServiceLabel('/web/mail'),'메일');
 assert.equal(usageServiceLabel('/web/openwebui'),'Open WebUI');
 assert.equal(usageServiceLabel('/api/service','내 서비스'),'내 서비스');
 assert.equal(usageServiceLabel('/api/custom'),'custom');
 assert.equal(usageServiceLabel('Gateway / 서비스 미지정'),'미지정');
 assert.equal(isUsageService('Gateway / 서비스 미지정'),false);
 const services=['/web/confluence','/web/groupware','/web/mail','/web/openwebui','Gateway / 서비스 미지정'];
 const colors=usageColors(services);
 assert.equal(new Set(Object.values(colors)).size,services.length);
 assert.deepEqual(usageColors([...services].reverse()),colors);
 assert.equal(usageAxisMaximum(1152),1200);
});

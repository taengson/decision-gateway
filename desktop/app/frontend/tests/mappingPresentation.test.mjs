import {test} from 'node:test';
import assert from 'node:assert/strict';
import {mappingAccessURL,mappingMethod,mappingSummary,mappingLabel,createMapping} from '../src/mappingPresentation.ts';
const config={listen:'172.16.100.205:4040',lan_http:true,mappings:[]};
test('existing settings select their effective access method without mutation',()=>{
 const m={prefix:'/web/mybee',target_url:'http://server',public_host:'mybee.localhost',lan_web_port:4048,entry_path:'/VO00',rewrite_origin:true};
 assert.equal(mappingMethod(m),'port');assert.equal(mappingAccessURL(config,m),'http://172.16.100.205:4048/VO00');
 assert.equal(mappingSummary(m),'전용 포트 4048 · HTTP · 출처 호환');assert.equal(m.public_host,'mybee.localhost');
 assert.equal(mappingAccessURL(config,{...m,https:{cert_file:'cert',key_file:'key'}}),'https://172.16.100.205:4048/VO00');
});
test('shared, host and API addresses remain distinct',()=>{
 const m={prefix:'/web/site',target_url:'http://server',entry_path:'/login'};
 assert.equal(mappingMethod(m),'shared');assert.equal(mappingAccessURL(config,m),'http://172.16.100.205:4040/web/site');
 assert.equal(mappingAccessURL(config,{...m,public_host:'site.localhost'}),'http://site.localhost:4040/login');
 assert.equal(mappingSummary({...m,type:'api',api_key_vault_ref:'opaque'}),'공유 경로 · API 키 연결');
 assert.equal(mappingAccessURL(config,{...m,type:'api'}),'http://172.16.100.205:4040/web/site');
});
test('optional display names preserve path identity and unnamed mappings',()=>{
 assert.equal(mappingLabel({name:'마이비',prefix:'/web/mybee',target_url:''},0),'마이비');
 assert.equal(mappingLabel({prefix:'/web/mybee',target_url:''},0),'mybee');
 assert.equal(mappingLabel({prefix:'',type:'api',target_url:''},3),'새 로컬 LLM 서비스 4');
});

test('new services get distinct usable shared paths without a service port',()=>{
 const existing=[{prefix:'/web/service-1',target_url:''},{prefix:'/api',target_url:''}];
 const web=createMapping(existing,'web');assert.equal(web.prefix,'/web-service-1');assert.equal(web.lan_web_port,undefined);
 const api=createMapping(existing,'api');assert.equal(api.prefix,'/api-service-1');assert.equal(api.type,'api');
 assert.equal(createMapping([], 'web').prefix,'/web/service-1');
 assert.equal(createMapping([{prefix:'',target_url:''},{prefix:'/',target_url:''}], 'web').prefix,'/web/service-1');
});

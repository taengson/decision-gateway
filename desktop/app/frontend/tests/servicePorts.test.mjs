import {test} from 'node:test';
import assert from 'node:assert/strict';
import {assignServicePorts,entryPageProposal} from '../src/servicePorts.ts';

test('a new web mapping needs no public hostname; existing and API ports remain unchanged',()=>{
 const mappings=[{prefix:'/web/mail',lan_web_port:4041,https:{cert_file:'cert',key_file:'key'}},{prefix:'/web/jira',lan_web_port:4043,active:false},{prefix:'/api',type:'api'},{prefix:'/web/mybee',target_url:'http://172.16.10.248:3000/VO00'}];
 const result=assignServicePorts('172.16.100.205:4040',mappings);
 assert.equal(result[3].lan_web_port,4042);
 assert.equal(result[2].lan_web_port,undefined);
 assert.equal(result[0],mappings[0]);assert.equal(result[1],mappings[1]);
 assert.equal(mappings[3].lan_web_port,undefined);
});
test('individual allocation changes only the requested mapping and can recreate a released port',()=>{
 const mappings=[{prefix:'/web/a'},{prefix:'/web/b'},{prefix:'/web/c',lan_web_port:4041}];
 const result=assignServicePorts('172.16.100.205:4040',mappings,1);
 assert.equal(result[0],mappings[0]);assert.equal(result[1].lan_web_port,4042);
 const released=result.map((m,i)=>i===1?{...m,lan_web_port:undefined}:m);
 assert.equal(assignServicePorts('172.16.100.205:4040',released,1)[1].lan_web_port,4042);
});
test('exhaustion fails without a partial assignment',()=>{
 const mappings=[{prefix:'/web/a'},{prefix:'/web/b'}];
 assert.throws(()=>assignServicePorts('172.16.100.205:65534',mappings),/포트가 부족/);
 assert.equal(mappings[0].lan_web_port,undefined);
});
test('extensionless start pages can be explicitly split from the resource base',()=>{
 assert.deepEqual(entryPageProposal({prefix:'/web/mybee',target_url:'http://172.16.10.248:3000/VO00'}),{target_url:'http://172.16.10.248:3000',entry_path:'/VO00'});
 assert.equal(entryPageProposal({target_url:'http://127.0.0.1/',prefix:'/a'}),null);
 assert.equal(entryPageProposal({target_url:'http://127.0.0.1/start',prefix:'/a',entry_path:'/login'}),null);
 assert.equal(entryPageProposal({target_url:'http://127.0.0.1/start?token=x',prefix:'/a'}),null);
});

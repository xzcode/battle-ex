// Run an independently authorized MCP client beside the source file.
// Supply only a short-lived, least-privilege token through stdin.
import fs from 'node:fs';
import { promises as fsp } from 'node:fs';
import { createHash } from 'node:crypto';
import assert from 'node:assert/strict';
import { Client } from '@modelcontextprotocol/sdk/client/index.js';
import { StreamableHTTPClientTransport } from '@modelcontextprotocol/sdk/client/streamableHttp.js';

const SIZE=429158415, SHA='b86278ee25f4ae108f63f7696801dac858ff87ceaab54e2a9384aba8544c9318';
const SOURCE='/fixture/Meteor_9.07_Setup.exe';
const [origin,id,dest]=process.argv.slice(2);
const u=new URL(origin);
assert.ok(u.protocol==='https:'&&u.pathname==='/'&&!u.search&&!u.hash&&!u.username&&!u.password);
assert.match(id,/^[A-Za-z0-9_-]{1,80}$/);
assert.match(dest,/^\/[A-Za-z]:\/.+\/bex-meteor-rcm-inbox-\d+-1\/candidate\.exe$/i);
const token=fs.readFileSync(0,'utf8').trim();
assert.ok(token.length>=32 && token.length<=8192,'Missing scoped MCP token');
const digest=async file=>{const h=createHash('sha256');for await(const b of fs.createReadStream(file))h.update(b);return h.digest('hex')};
assert.equal((await fsp.stat(SOURCE)).size,SIZE);
assert.equal(await digest(SOURCE),SHA);
const client=new Client({name:'ex-battle-disposable-meteor-upload',version:'1'});
let uploadId,file;
async function call(name,args={}) {
  const r=await client.callTool({name,arguments:args},undefined,{timeout:90000});
  if(r.isError)throw Error('MCP rejected '+name); // No sensitive response body.
  const t=r.content?.find(x=>x.type==='text');
  if(!t)throw Error('MCP response missing');
  return JSON.parse(t.text);
}
try {
  await client.connect(new StreamableHTTPClientTransport(new URL('/mcp',u),
    {requestInit:{headers:{Authorization:'Bearer '+token}}}));
  const tools=(await client.listTools()).tools.map(t=>t.name);
  for(const n of ['begin_upload','upload_chunk','finish_upload','cancel_upload'])assert.ok(tools.includes(n),n+' unavailable');
  const hosts=await call('list_hosts');
  const h=hosts.find(x=>x.host_id===id);
  assert.ok(h&&h.platform==='windows'&&h.transport==='native'&&h.allowExec===false,'Expected approved file-only Windows Native Agent');
  const root=dest.slice(0,-'/candidate.exe'.length);
  assert.ok(h.roots.length===1&&h.roots[0].toLowerCase()===root.toLowerCase(),'Host grant does not match exact inbox');
  const limits=(await call('get_config')).limits;
  assert.ok(limits.uploadBytes>=SIZE&&limits.uploadChunkBytes>0&&limits.uploadChunkBytes<=4*1024*1024);
  assert.equal((await call('host_probe',{host_id:id})).ok,true);
  const started=await call('begin_upload',{host_id:id,path:dest,size:SIZE,sha256:SHA});
  uploadId=started.upload_id;
  assert.equal(started.received,0);
  const chunk=Math.min(started.chunk_bytes,limits.uploadChunkBytes);
  assert.ok(Number.isInteger(chunk)&&chunk>0&&chunk<=4194304);
  file=await fsp.open(SOURCE,'r');
  let at=0,n=0;
  while(at<SIZE){
    const b=Buffer.allocUnsafe(Math.min(chunk,SIZE-at));
    const r=await file.read(b,0,b.length,at);
    assert.equal(r.bytesRead,b.length);
    const ack=await call('upload_chunk',{upload_id:uploadId,offset:at,data_base64:b.toString('base64')});
    at+=b.length;n++;assert.equal(ack.received,at);
    if(n%16===0||at===SIZE)console.log('UPLOAD '+at+'/'+SIZE+' bytes; chunks='+n);
  }
  await file.close();file=undefined;
  const result=await call('finish_upload',{upload_id:uploadId});
  uploadId=undefined;
  assert.equal(result.size,SIZE);assert.equal(result.sha256,SHA);
  // The receiver disconnects after independently verifying the file, so no
  // second remote metadata request is necessary after publication.
  console.log('PASS: chunked upload finished; exact size and SHA-256 acknowledged. Await independent Runner startup evidence.');
} finally {
  if(file)await file.close().catch(()=>{});
  if(uploadId)await call('cancel_upload',{upload_id:uploadId}).catch(()=>{});
  await client.close().catch(()=>{});
}

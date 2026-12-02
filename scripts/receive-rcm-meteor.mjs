// Opt-in, manually approved Remote Commander Native Agent handoff.
// No production admin credentials, no persistent remote agent, no remote exec.
import assert from 'node:assert/strict';
import fs from 'node:fs';
import { promises as fsp } from 'node:fs';
import path from 'node:path';
import os from 'node:os';
import { createHash, randomBytes, createCipheriv, createDecipheriv } from 'node:crypto';
import { spawn, execFileSync } from 'node:child_process';
import { setTimeout as sleep } from 'node:timers/promises';

const SIZE = 429158415;
const SHA = 'b86278ee25f4ae108f63f7696801dac858ff87ceaab54e2a9384aba8544c9318';
const AGENT_SHA = '1da77d7ec1fada4b47542e543069b0da41b47d42ad854b2e44968bb2918b393b';
const INVITE = /^([a-f0-9-]{36})\.([A-Za-z0-9_-]{43})$/;
const hex = b => createHash('sha256').update(b).digest('hex');
async function digestFile(p) {
  const h = createHash('sha256');
  for await (const b of fs.createReadStream(p)) h.update(b);
  return h.digest('hex');
}
function parseCode(code) {
  const m = INVITE.exec(code.trim());
  if (!m) throw Error('Expected a one-time Native Agent pairing code');
  return m;
}
function approvalKey(code) {
  parseCode(code);
  return createHash('sha256').update('ex-battle/rcm/approval/v1\0').update(code.trim()).digest();
}
function seal(code, payload) {
  const iv = randomBytes(12);
  const cipher = createCipheriv('aes-256-gcm', approvalKey(code), iv);
  cipher.setAAD(Buffer.from('ex-battle/rcm/approval/v1'));
  const body = Buffer.concat([cipher.update(JSON.stringify(payload)), cipher.final()]);
  return Buffer.concat([iv, cipher.getAuthTag(), body]).toString('base64url');
}
function unseal(code, encoded) {
  const b = Buffer.from(encoded, 'base64url');
  if (b.length <= 28 || b.length > 2048) throw Error('Invalid approval receipt');
  const d = createDecipheriv('aes-256-gcm', approvalKey(code), b.subarray(0,12));
  d.setAAD(Buffer.from('ex-battle/rcm/approval/v1'));
  d.setAuthTag(b.subarray(12,28));
  return JSON.parse(Buffer.concat([d.update(b.subarray(28)), d.final()]).toString('utf8'));
}
function controller(value) {
  const u = new URL(value);
  if (u.protocol !== 'https:' || u.pathname !== '/' || u.search || u.hash || u.username || u.password)
    throw Error('Expected a trusted HTTPS controller origin');
  return u;
}
function hosted() {
  if (process.platform !== 'win32' || process.env.GITHUB_ACTIONS !== 'true' ||
      process.env.RUNNER_ENVIRONMENT !== 'github-hosted' ||
      process.env.GITHUB_REPOSITORY !== 'xzcode/ex-battle' ||
      process.env.GITHUB_REF !== 'refs/heads/test/meteor-907-preflight' ||
      !/^\d+$/.test(process.env.GITHUB_RUN_ID ?? '') ||
      !/^\d+$/.test(process.env.GITHUB_RUN_ATTEMPT ?? ''))
    throw Error('Only the designated hosted Windows test branch is supported');
}
async function agentBytes(origin) {
  const response = await fetch(new URL('/agent/remote-commander-native.mjs', origin),
    { redirect:'error', signal:AbortSignal.timeout(20000) });
  if (!response.ok) throw Error('Controller Agent HTTP '+response.status);
  const data = Buffer.from(await response.arrayBuffer());
  if (data.length > 1024*1024 || hex(data) !== AGENT_SHA)
    throw Error('Native Agent digest changed; review and pin the new deployment first');
  return data;
}
async function post(origin, uri, body) {
  const response = await fetch(new URL(uri, origin), {
    method:'POST', headers:{'Content-Type':'application/json'},
    redirect:'error', signal:AbortSignal.timeout(15000), body:JSON.stringify(body)
  });
  if (!response.ok) throw Error('Pairing endpoint HTTP '+response.status);
  const text = await response.text();
  if (Buffer.byteLength(text) > 16384) throw Error('Oversize pairing response');
  return JSON.parse(text);
}
function protect(dir) {
  const out = execFileSync('whoami.exe',['/user','/fo','csv','/nh'],{encoding:'utf8',windowsHide:true});
  const sid = out.match(/S-1-\d+(?:-\d+)+/i)?.[0];
  if (!sid) throw Error('Cannot determine Runner account SID');
  execFileSync('icacls.exe',[dir,'/inheritance:r','/grant:r',
    '*'+sid+':(OI)(CI)F','*S-1-5-18:(OI)(CI)F'],{stdio:'ignore',windowsHide:true});
}
async function absent(p) {
  try { await fsp.lstat(p); } catch(e) { if(e.code==='ENOENT') return true; throw e; }
  return false;
}
async function receive() {
  hosted();
  if(process.env.BEX_RCM_CONSENT!=='true' || process.env.GITHUB_RUN_ATTEMPT!=='1')
    throw Error('Explicit temporary Agent consent and a fresh run are required');
  let code=process.env.RCM_CI_PAIR_CODE??'';
  delete process.env.RCM_CI_PAIR_CODE;
  const [,id,inviteToken]=parseCode(code);
  const origin=controller(process.env.RCM_CI_ORIGIN??'');
  delete process.env.RCM_CI_ORIGIN;
  const bytes=await agentBytes(origin); // Verify source BEFORE asking for approval.
  const run=process.env.GITHUB_RUN_ID, attempt=process.env.GITHUB_RUN_ATTEMPT;
  const temp=await fsp.realpath(process.env.RUNNER_TEMP);
  const inbox=path.join(temp,'bex-meteor-rcm-inbox-'+run+'-'+attempt);
  const verified=path.join(temp,'battle-ex-meteor-rcm-verified.exe');
  if(!await absent(inbox) || !await absent(verified)) throw Error('Runner fixture path already exists');
  const privateDir=await fsp.mkdtemp(path.join(temp,'bex-meteor-rcm-private-'));
  let child, exited, childResult, complete=false;
  try {
    protect(privateDir);
    await fsp.mkdir(inbox);
    protect(inbox);
    const script=path.join(privateDir,'agent.mjs');
    await fsp.writeFile(script,bytes,{flag:'wx'});
    execFileSync(process.execPath,['--check',script],{stdio:'ignore'});
    const root='/'+inbox.replaceAll('\\','/');
    const device='ex-battle-win-'+run+'-'+attempt;
    const request=await post(origin,'/agent/pair/request',{
      id,inviteToken,name:device,mode:'native',platform:'windows',
      username:os.userInfo().username,sshPort:22,root
    });
    if(!/^\d{6}$/.test(request.verificationCode)||!/^[A-Za-z0-9_-]{43}$/.test(request.claimToken))
      throw Error('Invalid pairing response');
    // Public CI logs contain only an encrypted receipt; the console administrator
    // obtains the PIN locally using their own secret invitation code.
    console.log('MANUAL_APPROVAL_RECEIPT='+seal(code,{
      invitationId:id,device,runId:run,attempt,root,verificationCode:request.verificationCode
    }));
    code='';
    console.log('Awaiting manual administrator approval for '+device+'. Keep exec disabled.');
    let approved;
    const approvalDeadline=Date.now()+14*60*1000;
    while(Date.now()<approvalDeadline) {
      await sleep(2500);
      const r=await post(origin,'/agent/pair/status',{id,claimToken:request.claimToken});
      if(r.state==='pending')continue;
      if(r.state!=='approved'||!/^[A-Za-z0-9_-]{1,80}$/.test(r.hostId)||!/^[A-Za-z0-9_-]{43}$/.test(r.agentToken))
        throw Error('Pairing rejected, expired or invalid');
      approved=r;break;
    }
    if(!approved)throw Error('Manual approval deadline reached');
    const tokenFile=path.join(privateDir,'agent-token');
    await fsp.writeFile(tokenFile,approved.agentToken+'\n',{flag:'wx'});
    // Agent does not receive repository credentials, invite code or inherited
    // Actions environment. The controller defaults this host to allowExec=false.
    const env={};
    const allowed=new Set(['SYSTEMROOT','WINDIR','SYSTEMDRIVE','PATH','PATHEXT','COMSPEC',
      'TEMP','TMP','USERPROFILE','USERNAME','USERDOMAIN','APPDATA','LOCALAPPDATA',
      'HOMEDRIVE','HOMEPATH','PUBLIC','PROGRAMDATA','PROGRAMFILES','PROGRAMFILES(X86)']);
    for(const [k,v] of Object.entries(process.env))if(allowed.has(k.toUpperCase()))env[k]=v;
    Object.assign(env,{RCM_CONTROLLER_URL:origin.origin,RCM_HOST_ID:approved.hostId,
      RCM_AGENT_TOKEN_FILE:tokenFile,RCM_ALLOWED_ROOT:inbox});
    child=spawn(process.execPath,[script],{env,cwd:privateDir,stdio:'ignore',windowsHide:true});
    exited=new Promise(resolve=>{
      child.once('error',()=>{childResult='spawn-error';resolve()});
      child.once('exit',()=>{childResult='exited';resolve()});
    });
    const destination=root+'/candidate.exe';
    console.log('APPROVED_HOST_ID='+approved.hostId);
    console.log('UPLOAD_DESTINATION='+destination);
    console.log('Expected '+SIZE+' bytes, exact SHA-256 '+SHA);
    const candidate=path.join(inbox,'candidate.exe');
    const transferDeadline=Date.now()+15*60*1000;
    while(Date.now()<transferDeadline && !childResult) {
      if(!await absent(candidate)) {
        // Chunked upload publishes the final filename only after validation.
        const stat=await fsp.lstat(candidate);
        if(!stat.isFile()||stat.isSymbolicLink()||stat.size!==SIZE)
          throw Error('Unexpected finalized candidate file');
        if(await digestFile(candidate)!==SHA)throw Error('Candidate SHA-256 mismatch');
        break;
      }
      await sleep(2000);
    }
    if(childResult||await absent(candidate))throw Error('Agent disconnected or upload deadline reached');
    // Disconnect the remote Agent before any game bytes are extracted/executed.
    if(!child.kill())throw Error('Could not stop temporary Agent');
    await Promise.race([exited,sleep(5000)]);
    if(!childResult)throw Error('Agent did not stop; do not launch game');
    await fsp.unlink(tokenFile);
    const stat=await fsp.lstat(candidate);
    if(!stat.isFile()||stat.isSymbolicLink()||stat.size!==SIZE||await digestFile(candidate)!==SHA)
      throw Error('Candidate changed after Agent shutdown');
    await fsp.copyFile(candidate,verified,fs.constants.COPYFILE_EXCL);
    if(await digestFile(verified)!==SHA)throw Error('Verified copy changed');
    complete=true;
    console.log('PASS: exact candidate received through approved Native Agent; Agent stopped and local token removed');
    console.log('Revoke/remove the disposable host from the controller now.');
  } finally {
    if(child&&!childResult) {
      child.kill();
      await Promise.race([exited,sleep(5000)]);
      if(!childResult)throw Error('Temporary Agent still running; Runner must be discarded without launching game');
    }
    await fsp.rm(inbox,{recursive:true,force:true});
    await fsp.rm(privateDir,{recursive:true,force:true});
    if(!complete)await fsp.rm(verified,{force:true});
  }
}
async function selfTest() {
  const c='00000000-0000-4000-8000-000000000001.'+'a'.repeat(43);
  const payload={verificationCode:'654321',device:'fixture',runId:'1'};
  const encoded=seal(c,payload);
  assert.deepEqual(unseal(c,encoded),payload);
  assert.throws(()=>unseal(c.slice(0,-1)+'b',encoded));
  assert.throws(()=>controller('http://example.invalid'));
  assert.throws(()=>controller('https://user:pass@example.invalid'));
  assert.throws(()=>controller('https://example.invalid/path'));
  assert.equal(controller('https://example.invalid/').origin,'https://example.invalid');
  console.log('PASS: encrypted manual approval receipt and HTTPS origin validation');
}
try {
  const cmd=process.argv[2];
  if(cmd==='self-test')await selfTest();
  else if(cmd==='approval') {
    // Feed the invite via hidden local stdin, never via command-line arguments.
    const code=fs.readFileSync(0,'utf8').trim();
    console.log(JSON.stringify(unseal(code,process.argv[3]??''),null,2));
  } else if(cmd==='preflight') {
    hosted();
    if(!process.env.RCM_CI_ORIGIN)console.log('NOT RUN: controller origin secret is not configured');
    else {
      const b=await agentBytes(controller(process.env.RCM_CI_ORIGIN));
      const d=await fsp.mkdtemp(path.join(process.env.RUNNER_TEMP,'bex-rcm-probe-'));
      try {const p=path.join(d,'agent.mjs');await fsp.writeFile(p,b);
        execFileSync(process.execPath,['--check',p],{stdio:'ignore'});
        console.log('PASS: hosted Runner reached the controller and verified the exact Native Agent source');
      } finally {await fsp.rm(d,{recursive:true,force:true});}
    }
  } else if(cmd==='receive')await receive();
  else throw Error('Expected self-test, approval, preflight or receive');
} catch(e) {
  // Avoid logging fetch causes, invitation data, private URLs or response bodies.
  const safe=String(e?.message??'').replace(/https?:\/\/\S+/gi,'[url]');
  console.error('OPEN: '+safe.slice(0,240));process.exitCode=1;
}

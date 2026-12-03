const {chromium}=require('playwright');
const WEB=process.env.E2E_WEB_BASE||'http://127.0.0.1:3000';
const PROVIDER_STATS=process.env.E2E_PROVIDER_STATS||'http://127.0.0.1:18082/test/stats';
const DEV_TOKEN=process.env.E2E_DEV_TOKEN||'dev-token-p81-user-a'; const fs=require('fs');
const API=process.env.E2E_API_BASE||'http://127.0.0.1:18080/api/v1', AUTH={'Authorization':`Bearer ${DEV_TOKEN}`,'Content-Type':'application/json'}, UNIT='11000000-0000-4000-8000-000000000001';
async function create(title){const r=await fetch(`${API}/conversations`,{method:'POST',headers:AUTH,body:JSON.stringify({education_unit_id:UNIT,title})});if(!r.ok)throw new Error(await r.text());return (await r.json()).data.id}
async function stats(){const r=await fetch(PROVIDER_STATS);return (await r.json()).counters}
async function login(p){await p.goto(`${WEB}/login`);await p.locator('#email').fill('user-a@example.test');await p.locator('#password').fill('password123');await Promise.all([p.waitForURL('**/dashboard'),p.getByRole('button',{name:'Masuk'}).click()])}
async function open(p,cid){await p.goto(`${WEB}/conversations/${cid}`);await p.locator('#chat-message').waitFor();await p.waitForFunction(()=>!document.querySelector('#chat-message')?.disabled)}
async function send(p,text){const promise=p.waitForResponse(r=>r.url().includes('/messages')&&r.request().method()==='POST',{timeout:15000});await p.locator('#chat-message').fill(text);await p.locator('#chat-message').press('Enter');return await promise}
async function state(p){return p.evaluate(()=>({articles:[...document.querySelectorAll('article')].map(x=>x.innerText),alerts:[...document.querySelectorAll('[role=alert]')].map(x=>x.innerText),processing:document.body.innerText.includes('Asisten sedang memproses'),recovering:document.body.innerText.includes('Memulihkan eksekusi'),inputDisabled:document.querySelector('#chat-message')?.disabled}))}
(async()=>{
 const browser=await chromium.launch({headless:true,executablePath:process.env.HOME+'/.cache/ms-playwright/chromium-1187/chrome-linux/chrome',args:['--no-sandbox']}); const context=await browser.newContext({viewport:{width:1440,height:1000}}); const p=await context.newPage(); await login(p);
 const out={};
 // persisted history refresh
 const historyCid='fb2de05a-7612-4730-b81f-2ceef4f093c9'; const hb=await stats(); await open(p,historyCid); await p.getByText('Jawaban deterministic untuk: browser normal smoke',{exact:true}).waitFor(); await p.reload(); await p.getByText('Jawaban deterministic untuk: browser normal smoke',{exact:true}).waitFor(); await p.waitForTimeout(300); const ha=await stats(); out.history={conversation_id:historyCid,before_requests:hb.requests||0,after_requests:ha.requests||0,state:await state(p)};
 // knowledge visible evidence
 const kcid=await create('P8.1 browser knowledge'); await open(p,kcid); const kr=await send(p,'Apa syarat PPDB SD?'); await p.getByText('Syarat PPDB SD Unit A',{exact:true}).waitFor({timeout:15000}); await p.getByText('Jawaban deterministic untuk: Apa syarat PPDB SD?',{exact:false}).waitFor({timeout:15000}).catch(()=>{}); await p.waitForTimeout(500); out.knowledge={conversation_id:kcid,status:kr.status(),headers:kr.headers(),state:await state(p)};
 // UI cancellation and partial recovery
 const ccid=await create('P8.1 browser cancel'); await open(p,ccid); const cr=await send(p,'slow UI cancellation'); const runid=cr.headers()['x-run-id']; await p.getByText('Jawaban setelah jeda pan',{exact:true}).waitFor({timeout:15000}); await p.getByRole('button',{name:'Hentikan'}).click(); await p.getByText(/Eksekusi dibatalkan/).waitFor({timeout:15000}); await p.waitForTimeout(300); out.cancel={conversation_id:ccid,run_id:runid,state:await state(p)};
 // provider failure and partial recovery
 const fcid=await create('P8.1 browser failure'); await open(p,fcid); const fr=await send(p,'partial fail browser'); const frid=fr.headers()['x-run-id']; await p.getByText('Jawaban sebagian tersimp',{exact:true}).waitFor({timeout:15000}); await p.getByRole('alert').waitFor({timeout:15000}); await p.waitForTimeout(500); out.failure={conversation_id:fcid,run_id:frid,state:await state(p)};
 fs.writeFileSync('/tmp/alulum-p81-evidence/browser-recovery.json',JSON.stringify(out,null,2)); console.log(JSON.stringify(out,null,2)); await browser.close();
})().catch(e=>{console.error(e);process.exit(1)});

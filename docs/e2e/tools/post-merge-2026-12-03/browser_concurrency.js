const { chromium } = require('playwright');
const WEB=process.env.E2E_WEB_BASE||'http://127.0.0.1:3000';
const PROVIDER_STATS=process.env.E2E_PROVIDER_STATS||'http://127.0.0.1:18082/test/stats';
const DEV_TOKEN=process.env.E2E_DEV_TOKEN||'dev-token-p81-user-a';
const fs=require('fs');
const API=process.env.E2E_API_BASE||'http://127.0.0.1:18080/api/v1';
const AUTH={'Authorization':`Bearer ${DEV_TOKEN}`,'Content-Type':'application/json'};
const UNIT='11000000-0000-4000-8000-000000000001';
async function createConversation(i){
 const r=await fetch(`${API}/conversations`,{method:'POST',headers:AUTH,body:JSON.stringify({education_unit_id:UNIT,title:`P8.1 browser concurrency verified ${i}`})});
 if(!r.ok) throw new Error(`create ${r.status} ${await r.text()}`);
 return (await r.json()).data.id;
}
async function providerRequests(){const r=await fetch(PROVIDER_STATS);return (await r.json()).counters.requests||0}
async function login(page){
 await page.goto(`${WEB}/login`);
 await page.locator('#email').fill('user-a@example.test');
 await page.locator('#password').fill('password123');
 await Promise.all([page.waitForURL('**/dashboard'),page.getByRole('button',{name:'Masuk'}).click()]);
}
async function openConversation(page,cid){
 await page.goto(`${WEB}/conversations/${cid}`);
 await page.locator('#chat-message').waitFor({state:'visible'});
 await page.waitForFunction(()=>!document.querySelector('#chat-message')?.disabled);
}
async function submit(page,text){
 const responsePromise=page.waitForResponse(r=>r.url().includes('/messages')&&r.request().method()==='POST',{timeout:15000});
 await page.locator('#chat-message').fill(text);
 await page.locator('#chat-message').press('Enter');
 return await responsePromise;
}
async function state(page){
 return await page.evaluate(()=>({articles:[...document.querySelectorAll('article')].map(x=>x.innerText),alerts:[...document.querySelectorAll('[role=alert]')].map(x=>x.innerText),processing:document.body.innerText.includes('Asisten sedang memproses'),recovering:document.body.innerText.includes('Memulihkan eksekusi')}));
}
(async()=>{
 const browser=await chromium.launch({headless:true,executablePath:process.env.HOME+'/.cache/ms-playwright/chromium-1187/chrome-linux/chrome',args:['--no-sandbox']});
 const context=await browser.newContext({viewport:{width:1440,height:1000}});
 const tabA=await context.newPage(); const tabB=await context.newPage();
 for (const [name,p] of [['A',tabA],['B',tabB]]) p.on('pageerror',e=>console.log(`PAGEERROR ${name}`,e.message));
 await login(tabA); await tabB.goto(`${WEB}/dashboard`);
 const rounds=[];
 for(let i=1;i<=10;i++){
  const cid=await createConversation(i);
  await Promise.all([openConversation(tabA,cid),openConversation(tabB,cid)]);
  const before=await providerRequests();
  const responseA=await submit(tabA,`concurrent A round ${i}`);
  if(responseA.status()!==200) throw new Error(`round ${i} A ${responseA.status()} ${await responseA.text()}`);
  const responseB=await submit(tabB,`concurrent B round ${i}`);
  const headers=responseB.headers(); const status=responseB.status(); let body='';
  try{body=await responseB.text()}catch{}
  if(status!==409) throw new Error(`round ${i} B ${status} ${body}`);
  if(!headers['x-run-id']||!headers['x-run-status']||headers['x-idempotency-replay']!=='true') throw new Error(`round ${i} missing headers ${JSON.stringify(headers)}`);
  const expected=`concurrent A round ${i}`;
  for(const p of [tabA,tabB]){
   await p.getByText('Jawaban concurrent deterministic.',{exact:true}).waitFor({timeout:15000});
   await p.waitForFunction(expected=>document.body.innerText.includes(expected)&&!document.body.innerText.includes('Asisten sedang memproses')&&!document.body.innerText.includes('Memulihkan eksekusi'),expected);
  }
  await tabA.waitForTimeout(250);
  const [stateA,stateB]=await Promise.all([state(tabA),state(tabB)]);
  for(const [label,s,expected] of [['A',stateA,`concurrent A round ${i}`],['B',stateB,`concurrent A round ${i}`]]){
   const texts=s.articles.map(x=>x.trim());
   if(texts.length!==2||!texts[0].includes(expected)||!texts[1].includes('Jawaban concurrent deterministic.')||s.processing||s.recovering) throw new Error(`round ${i} tab ${label} state ${JSON.stringify(s)}`);
   if(s.alerts.length) throw new Error(`round ${i} tab ${label} alerts ${JSON.stringify(s.alerts)}`);
  }
  const after=await providerRequests();
  rounds.push({round:i,conversation_id:cid,status,headers,body:JSON.parse(body),provider_delta:after-before,tab_a:stateA,tab_b:stateB});
  console.log(`ROUND ${i} PASS run=${headers['x-run-id']} status=${headers['x-run-status']} provider_delta=${after-before}`);
 }
 fs.writeFileSync('/tmp/alulum-p81-evidence/browser-concurrency-10.json',JSON.stringify(rounds,null,2));
 console.log(JSON.stringify(rounds.map(x=>({round:x.round,conversation_id:x.conversation_id,status:x.status,run_id:x.headers['x-run-id'],run_status:x.headers['x-run-status'],replay:x.headers['x-idempotency-replay'],provider_delta:x.provider_delta,tab_a_articles:x.tab_a.articles,tab_b_articles:x.tab_b.articles})),null,2));
 await browser.close();
})().catch(e=>{console.error(e);process.exit(1)});

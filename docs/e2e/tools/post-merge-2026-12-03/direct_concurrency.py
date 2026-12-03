import asyncio, json, os, httpx
from pathlib import Path

BASE=os.environ.get('E2E_API_BASE','http://127.0.0.1:18080/api/v1')
TOKEN=os.environ.get('E2E_DEV_TOKEN','dev-token-p81-user-a')
UNIT='11000000-0000-4000-8000-000000000001'
HEAD={'Authorization':f'Bearer {TOKEN}'}

async def create_conversation(client, title):
    r=await client.post(f'{BASE}/conversations',headers=HEAD,json={'education_unit_id':UNIT,'title':title})
    r.raise_for_status(); return r.json()['data']['id']

async def submit(client,cid,key,text,start):
    await start.wait()
    async with client.stream('POST',f'{BASE}/conversations/{cid}/messages',headers={**HEAD,'Content-Type':'application/json','Idempotency-Key':key},json={'message':text}) as r:
        body=(await r.aread()).decode()
        return {'status':r.status_code,'headers':{k.lower():v for k,v in r.headers.items()},'body':body,'key':key,'text':text}

async def main():
    rounds=[]
    async with httpx.AsyncClient(timeout=30) as client:
        for i in range(1,11):
            cid=await create_conversation(client,f'P8.1 concurrency round {i}')
            before=(await client.get(os.environ.get('E2E_PROVIDER_STATS','http://127.0.0.1:18082/test/stats'))).json()['counters'].get('requests',0)
            start=asyncio.Event()
            a=asyncio.create_task(submit(client,cid,f'p81-race-{i}-a',f'concurrent A round {i}',start))
            b=asyncio.create_task(submit(client,cid,f'p81-race-{i}-b',f'concurrent B round {i}',start))
            start.set(); results=await asyncio.gather(a,b)
            after=(await client.get(os.environ.get('E2E_PROVIDER_STATS','http://127.0.0.1:18082/test/stats'))).json()['counters'].get('requests',0)
            winner=next((x for x in results if x['status']==200),None)
            losers=[x for x in results if x['status']==409]
            assert winner and len(losers)==1,(i,results)
            loser=losers[0]
            assert loser['headers'].get('x-run-id'),loser
            assert loser['headers'].get('x-run-status') in {'queued','running'},loser
            assert loser['headers'].get('x-idempotency-replay')=='true',loser
            assert json.loads(loser['body'])['error']['code']=='ACTIVE_EXECUTION',loser
            rid=loser['headers']['x-run-id']
            execution=(await client.get(f'{BASE}/ai/runs/{rid}',headers=HEAD)).json()['data']
            assert execution['id']==rid and execution['conversation_id']==cid
            rounds.append({'round':i,'conversation_id':cid,'requests':results,'provider_requests_delta':after-before,'resolved_execution':execution})
    Path('/tmp/alulum-p81-evidence/concurrency-10.json').write_text(json.dumps(rounds,indent=2))
    print(json.dumps([{'round':x['round'],'conversation_id':x['conversation_id'],'winner':next(r['key'] for r in x['requests'] if r['status']==200),'loser_status':next(r['status'] for r in x['requests'] if r['status']==409),'loser_run_id':next(r['headers']['x-run-id'] for r in x['requests'] if r['status']==409),'loser_run_status':next(r['headers']['x-run-status'] for r in x['requests'] if r['status']==409),'provider_delta':x['provider_requests_delta']} for x in rounds],indent=2))

asyncio.run(main())

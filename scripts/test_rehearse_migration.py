"""Launcher failure/cleanup tests; subprocesses are mocked, no Docker is used."""
import importlib.util
import json
import os
from pathlib import Path
import signal
import socket
import subprocess
import tempfile
import unittest
from unittest.mock import patch

spec=importlib.util.spec_from_file_location('local_rehearsal',Path(__file__).with_name('rehearse-migration.py'))
launcher=importlib.util.module_from_spec(spec)
spec.loader.exec_module(launcher)

class LauncherTests(unittest.TestCase):
 def run_case(self, failure=None, endpoint=None, env=None):
  temporary=tempfile.TemporaryDirectory();self.addCleanup(temporary.cleanup);base=Path(temporary.name)
  sock=socket.socket(socket.AF_UNIX);sock.bind(str(base/'docker.sock'));self.addCleanup(sock.close)
  endpoint=endpoint or 'unix://'+str(base/'docker.sock')
  out=base/'evidence';objects={};removed=[];runs=[];ready_counts={};ready_ids=set();clock=[0.0]
  def completed(args,code=0,stdout=b'',stderr=b''):
   return subprocess.CompletedProcess(args,code,stdout,stderr)
  def fake(args,**kw):
   runs.append(args)
   a=args[3:] if len(args)>2 and args[:2]==['docker','--host'] else args[1:]
   if a[:2]==['context','show']:return completed(args,stdout=b'desktop-linux\n')
   if a[:2]==['context','inspect']:return completed(args,stdout=json.dumps(endpoint).encode())
   if a[:2]==['image','inspect']:return completed(args,stdout=('sha256:'+'a'*64).encode())
   if a and a[0]=='run':
    cid=('b' if not objects else 'c')*64;name=a[a.index('--name')+1]
    labels={};
    for i,x in enumerate(a):
     if x=='--label':k,v=a[i+1].split('=',1);labels[k]=v
    objects[cid]={'Id':cid,'Name':'/'+name,'Config':{'Labels':labels}}
    Path(a[a.index('--cidfile')+1]).write_text(cid)
    if failure=='ambiguous':raise subprocess.TimeoutExpired(args,1)
    if failure=='signal':signal.raise_signal(signal.SIGTERM)
    return completed(args,stdout=cid.encode())
   if a and a[0]=='port':return completed(args,stdout=b'127.0.0.1:55192\n')
   if a and a[0]=='exec':
    if 'pg_isready' in a:
     self.assertEqual(a,['exec',a[1],'pg_isready','-h','127.0.0.1','-U','aggro_rehearsal_admin','-d','postgres'])
     self.assertIn(a[1],objects);self.assertGreater(kw['timeout'],0);self.assertLessEqual(kw['timeout'],10)
     ready_counts[a[1]]=ready_counts.get(a[1],0)+1
     if failure=='readiness-probe-timeout':raise subprocess.TimeoutExpired(args,kw['timeout'])
     if failure=='readiness-permanent' or (failure=='target-readiness-permanent' and a[1]=='c'*64):return completed(args,2)
     if failure=='readiness-transient' and ready_counts[a[1]]<3:return completed(args,2 if ready_counts[a[1]]==1 else 1)
     ready_ids.add(a[1]);return completed(args)
    if '--version' in a:return completed(args,stdout=(a[-2]+' (PostgreSQL) 16.13').encode())
    if 'pg_dump' in a:kw['stdout'].write(b'PGDMP-local-fixture')
    if 'pg_restore' in a and failure=='restore':return completed(args,2,stderr=b'fixture restore failed')
    return completed(args)
   if a and a[0]=='inspect':
    candidate=a[-1];obj=objects.get(candidate)
    if obj is None:obj=next((x for x in objects.values() if x['Name']=='/'+candidate),None)
    if obj is None:return completed(args,1,stderr=b'error: no such object: '+candidate.encode())
    if failure=='identity':obj={**obj,'Name':'/someone-else'}
    return completed(args,stdout=json.dumps(obj).encode())
   if a and a[0]=='rm':
    removed.append(a[-1]);objects.pop(a[-1],None);return completed(args)
   if '-mode' in a and a[a.index('-mode')+1]=='prepare':self.assertEqual(ready_ids,{'b'*64,'c'*64})
   return completed(args)
  values={'REHEARSAL_GO':'/local/pinned-go'};values.update(env or {})
  def advance(seconds):clock[0]+=seconds
  with patch.dict(os.environ,values,clear=True),patch.object(subprocess,'run',side_effect=fake),patch.object(launcher.time,'monotonic',side_effect=lambda:clock[0]),patch.object(launcher.time,'sleep',side_effect=advance),patch('sys.argv',['rehearsal','--out',str(out)]):
   code=launcher.main()
  return code,json.loads((out/'run.json').read_text()),removed,runs
 def test_remote_daemon_is_rejected_before_container_creation(self):
  code,r,removed,runs=self.run_case(endpoint='ssh://cloud-docker')
  self.assertEqual(code,1);self.assertEqual(r['containers'],[]);self.assertEqual(removed,[])
  self.assertFalse(any('run' in a for a in runs))
 def test_environment_host_override_is_rejected(self):
  code,r,_,runs=self.run_case(env={'DOCKER_HOST':'tcp://cloud:2376'})
  self.assertEqual(code,1);self.assertEqual(runs,[])
 def test_failed_restore_removes_only_both_created_ids(self):
  code,r,removed,_=self.run_case('restore')
  self.assertEqual(code,1);self.assertEqual(r['failurePhase'],'restore')
  self.assertEqual(removed,['c'*64,'b'*64]);self.assertTrue(all(x['removed'] for x in r['cleanup']))
 def test_lost_creation_response_reconciles_cidfile_and_labels(self):
  code,r,removed,_=self.run_case('ambiguous')
  self.assertEqual(code,1);self.assertEqual(removed,['b'*64]);self.assertTrue(r['cleanup'][0]['removed'])
 def test_identity_mismatch_is_never_deleted(self):
  code,r,removed,_=self.run_case('identity')
  self.assertEqual(code,1);self.assertEqual(removed,[]);self.assertFalse(any(x['removed'] for x in r['cleanup']))
 def test_sigterm_enters_cleanup_and_records_failure(self):
  code,r,removed,_=self.run_case('signal')
  self.assertEqual(code,1);self.assertIn('signal',r['error']);self.assertEqual(removed,['b'*64])
 def test_transient_tcp_not_ready_waits_before_prepare(self):
  code,r,removed,runs=self.run_case('readiness-transient')
  self.assertEqual(code,0);self.assertTrue(r['passed']);self.assertEqual(removed,['c'*64,'b'*64])
  probes=[a for a in runs if 'pg_isready' in a]
  self.assertEqual(len(probes),6)
  self.assertEqual([a[4] for a in probes],['b'*64]*3+['c'*64]*3)
  prepare=next(i for i,a in enumerate(runs) if '-mode' in a and a[a.index('-mode')+1]=='prepare')
  self.assertTrue(all(i<prepare for i,a in enumerate(runs) if 'pg_isready' in a))
  self.assertFalse(r['targetPITRQualified']);self.assertEqual(r['cloudResourcesCreated'],0)
 def test_permanent_tcp_not_ready_stops_at_deadline_and_cleans(self):
  code,r,removed,runs=self.run_case('readiness-permanent')
  self.assertEqual(code,1);self.assertEqual(r['failurePhase'],'start-source')
  self.assertIn('readiness timeout',r['error']);self.assertEqual(removed,['b'*64])
  self.assertTrue(r['cleanup'][0]['removed'])
  self.assertGreaterEqual(r['elapsedSeconds'],59);self.assertLessEqual(r['elapsedSeconds'],60)
  self.assertFalse(any('-mode' in a for a in runs))
  self.assertEqual(sum(a[3:4]==['run'] for a in runs),1)
 def test_target_tcp_deadline_cleans_both_exact_containers(self):
  code,r,removed,runs=self.run_case('target-readiness-permanent')
  self.assertEqual(code,1);self.assertEqual(r['failurePhase'],'start-target')
  self.assertIn('readiness timeout',r['error']);self.assertEqual(removed,['c'*64,'b'*64])
  self.assertTrue(all(x['removed'] for x in r['cleanup']))
  self.assertFalse(any('-mode' in a for a in runs))
 def test_tcp_probe_subprocess_timeout_cleans_without_prepare(self):
  code,r,removed,runs=self.run_case('readiness-probe-timeout')
  self.assertEqual(code,1);self.assertEqual(r['failurePhase'],'start-source')
  self.assertEqual(removed,['b'*64]);self.assertTrue(r['cleanup'][0]['removed'])
  self.assertFalse(any('-mode' in a for a in runs))
  self.assertEqual(sum('pg_isready' in a for a in runs),1)
 def test_success_requires_verified_cleanup(self):
  code,r,removed,_=self.run_case()
  self.assertEqual(code,0);self.assertTrue(r['passed']);self.assertEqual(removed,['c'*64,'b'*64])
  self.assertFalse(r['targetPITRQualified']);self.assertEqual(r['cloudResourcesCreated'],0)

if __name__=='__main__':unittest.main()

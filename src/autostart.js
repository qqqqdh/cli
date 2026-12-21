import fs from 'node:fs';
import path from 'node:path';
import os from 'node:os';
import {projectKey} from './trust.js';

const xml=s=>s.replaceAll('&','&amp;').replaceAll('<','&lt;').replaceAll('>','&gt;');
const desktop=s=>'"'+s.replaceAll('\\','\\\\\\\\').replaceAll('"','\\\\"').replaceAll('$','\\\\$').replaceAll('\x60','\\\\\x60').replaceAll('%','%%')+'"';
export function startupEntry(cwd,platform=process.platform,home=os.homedir(),appdata=process.env.APPDATA){
  const root=fs.realpathSync(cwd);
  const name='ollacode-'+projectKey(root).slice(0,16);
  const bin=path.resolve(process.argv[1]);
  const args=[process.execPath,bin,'service-login',root,projectKey(root)];
  if(args.some(s=>/[\n\r]/.test(s)))throw Error('시작 경로에 줄바꿈을 사용할 수 없습니다.');
  if(platform==='win32'){
    if(!appdata||args.some(s=>/["%\x00]/.test(s)))throw Error('Windows 시작 경로 확인 필요');
    return {file:path.join(appdata,'Microsoft/Windows/Start Menu/Programs/Startup',name+'.cmd'),
      text:'@echo off\r\nsetlocal DisableDelayedExpansion\r\nchcp 65001 >nul\r\n'+args.map(s=>'"'+s+'"').join(' ')+'\r\n'};
  }
  if(platform==='darwin'){
    return {file:path.join(home,'Library/LaunchAgents/dev.'+name+'.plist'),
      text:'<?xml version="1.0" encoding="UTF-8"?>\n<plist version="1.0"><dict><key>Label</key><string>dev.'+name+'</string><key>ProgramArguments</key><array>'+args.map(a=>'<string>'+xml(a)+'</string>').join('')+'</array><key>RunAtLoad</key><true/></dict></plist>\n'};
  }
  if(platform!=='linux')throw Error('지원하지 않는 로그인 환경');
  return {file:path.join(home,'.config/autostart',name+'.desktop'),
    text:'[Desktop Entry]\nType=Application\nName=Ollacode '+name+'\nExec='+args.map(desktop).join(' ')+'\nTerminal=false\n'};
}
export function startup(cwd,action='status',entry=startupEntry(cwd)){
  const {file,text}=entry;
  const stat=fs.lstatSync(file,{throwIfNoEntry:false});
  if(stat&&(!stat.isFile()||stat.nlink!==1||fs.readFileSync(file,'utf8')!==text))
    throw Error('등록 파일이 변경되어 덮어쓰지 않습니다. '+file);
  if(action==='on'&&!stat){
    fs.mkdirSync(path.dirname(file),{recursive:true});
    fs.writeFileSync(file,text,{flag:'wx',mode:0o600});
  }else if(action==='off'&&stat)fs.unlinkSync(file);
  else if(!['on','off','status'].includes(action))throw Error('service autostart on|off|status');
  return '로그인 시 작업 서버 '+(fs.existsSync(file)?'ON':'OFF')+' · '+file;
}

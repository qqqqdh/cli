import {Live} from './live.js';
import {stripVTControlCharacters as clean} from 'node:util';

// Only render the content of a JSON answer. Never display partial tool arguments.
export function answerStream(print){
  let raw='',start=false,done=false;
  return part=>{
    if(done)return;
    raw+=part;
    if(!start){
      const prefix=/^\s*(?:```(?:json)?\s*)?\{\s*"answer"\s*:\s*"/i.exec(raw);
      if(!prefix){if(raw.length>256)done=true;return;}
      raw=raw.slice(prefix[0].length);start=true;
    }
    let i=0;
    while(i<raw.length){
      if(raw[i]==='"'){done=true;break;}
      if(raw[i]==='\\'){
        const length=raw[i+1]==='u'?6:2;
        if(i+length>raw.length)break;
        i+=length;
      }else i++;
    }
    if(i){
      try{print(clean(JSON.parse('"'+raw.slice(0,i)+'"')));}catch{done=true;}
      raw=raw.slice(i);
    }
  };
}
export class EditSession {
  constructor(provider,model,live,effort){
    this.live=live??new Live(provider,model,undefined,effort);
    this.reset();
  }
  reset(){this.live.close();this.prefix=[];this.tools='';}
  async request(messages,tools,contract,print,signal){
    const rows=messages.map(m=>JSON.stringify(m));
    const schema=JSON.stringify(tools);
    const reuse=this.live.child&&this.tools===schema&&rows.length>this.prefix.length&&
      this.prefix.every((line,i)=>rows[i]===line);
    if(!reuse)this.reset();
    const context=reuse?{additionalMessages:messages.slice(this.prefix.length+(messages[this.prefix.length]?.role==='assistant'?1:0))}:{messages,tools};
    const prompt='Act as the model for Ollacode. Never use native tools. Use the supplied JSON tool contract only. '+contract+'\n'+JSON.stringify(context);
    const render=tools.length?answerStream(print):print;
    try{
      const text=await this.live.ask(prompt,render,signal);
      this.prefix=rows;this.tools=schema;
      return {text,usage:this.live.lastUsage??{}};
    }catch(e){this.reset();throw e;}
  }
}

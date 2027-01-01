// In-page recorder for both loaders: game canvas + game sound, saved by hal to Download/hal-rec.
(()=>{
const dests=new Map(),media=new Set();
const connect=AudioNode.prototype.connect;
const destFor=c=>{let d=dests.get(c);if(!d){d=c.createMediaStreamDestination();dests.set(c,d)}return d};
AudioNode.prototype.connect=function(t,...a){const r=connect.call(this,t,...a);
 try{if(t instanceof AudioDestinationNode&&t.context instanceof AudioContext)connect.call(this,destFor(t.context))}catch(e){}return r};
let active=null;
const tap=el=>{if(!active||active.tapped.has(el)||!el.captureStream)return;
 const go=()=>{try{const s=el.captureStream();if(!active||!s.getAudioTracks().length)return;active.tapped.add(el);connect.call(active.ctx.createMediaStreamSource(s),active.dest)}catch(e){}};
 if(el.readyState>2)go();else el.addEventListener('playing',go,{once:true})};
const play=HTMLMediaElement.prototype.play;
HTMLMediaElement.prototype.play=function(){media.add(this);const r=play.call(this);tap(this);return r};
addEventListener('DOMContentLoaded',()=>{
 for(const b of document.querySelectorAll('button'))if(b.textContent==='Record')b.style.display='none';
 const btn=document.createElement('button');btn.textContent='● Rec';
 btn.style.cssText='position:fixed;top:8px;right:8px;left:auto;bottom:auto;z-index:99;padding:6px 10px;opacity:.85';
 document.body.appendChild(btn);
 btn.onclick=()=>{
  if(active){active.rec.stop();return}
  const c=document.querySelector('canvas');
  const type=['video/mp4;codecs=avc1,mp4a.40.2','video/mp4','video/webm;codecs=vp8,opus','video/webm'].find(t=>window.MediaRecorder&&MediaRecorder.isTypeSupported(t));
  if(!c||!type){btn.textContent='Cannot record here';return}
  const stream=c.captureStream(30),ctx=[...dests.keys()].filter(x=>x.state!=='closed').pop()||new AudioContext(),dest=destFor(ctx);
  ctx.resume();for(const t of dest.stream.getAudioTracks())stream.addTrack(t.clone());
  const rec=new MediaRecorder(stream,{mimeType:type,videoBitsPerSecond:4e6}),parts=[],began=performance.now();
  const clock=setInterval(()=>btn.textContent=`■ ${Math.round((performance.now()-began)/1000)} s`,500);
  rec.ondataavailable=e=>parts.push(e.data);
  rec.onstop=async()=>{clearInterval(clock);active=null;stream.getTracks().forEach(t=>t.stop());
   const blob=new Blob(parts,{type}),ext=type.includes('mp4')?'mp4':'webm',who=window.Castle?'castle':'hercules';
   btn.textContent='Saving…';btn.disabled=true;
   try{const r=await fetch(`/api/rec?who=${who}&ext=${ext}`,{method:'POST',headers:{'X-Hal-Editor':'1'},body:blob});
    if(!r.ok)throw 0;btn.textContent='Saved '+(await r.json()).name}
   catch(e){const a=document.createElement('a');a.href=URL.createObjectURL(blob);a.download=`${who}-${Date.now()}.${ext}`;a.click();btn.textContent='Downloaded'}
   btn.disabled=false;setTimeout(()=>{if(!active)btn.textContent='● Rec'},3000)};
  active={rec,ctx,dest,tapped:new Set()};rec.start(1000);btn.textContent='■ 0 s';
  for(const el of media)if(!el.paused)tap(el)}})})();

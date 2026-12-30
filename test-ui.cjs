const assert = require('node:assert/strict');
const path = require('node:path');
const {chromium}=require('playwright');
const bin=require('@sparticuz/chromium');
(async()=>{
 const browser=await chromium.launch({executablePath:await bin.executablePath(),headless:true,args:[...bin.args,'--allow-file-access-from-files']});
 const p=await browser.newPage({viewport:{width:1260,height:880},deviceScaleFactor:1});
 let errors=[];p.on('pageerror',e=>errors.push(String(e)));
 await p.addInitScript(()=>{
  window.testDevices=[];
  window.lumenBridge=(token,id,op,q)=>{
   const status={Devices:window.testDevices,Selected:'',Root:'D:\\Lumen Backup',Free:1000000000,Busy:false,Choosing:false,Photos:true,Videos:true,Documents:false,Auto:false,Armed:false,Last:'',Pending:0,Revision:0};
   const result=op==='status'?status:op==='query'?{Counts:{'All files':0},Bytes:0,Total:0,Rows:[],Years:[],Folders:[],Matches:[],Revision:0}:null;
   setTimeout(()=>window.resolveLumen(id,result,''),0);return Promise.resolve();
  };
 });
 await p.goto('file://'+path.resolve(__dirname,'ui.html'));
 await p.waitForFunction(()=>document.querySelector('#status').textContent==='Waiting for USB');
 assert.equal(await p.locator('#device').textContent(),'Android phone');
 assert.equal(await p.locator('#generic-handset').count(),1);
 assert.ok(await p.locator('#full').isDisabled());
 await p.locator('#help').click(); assert.ok((await p.locator('#body').innerText()).includes('Android phone')); await p.locator('#close').click();
 await p.evaluate(()=>{window.testDevices=[{Key:'test-a',Name:'Example device A'},{Key:'test-b',Name:'Example device B'}]});
 await p.waitForFunction(()=>document.querySelector('#status').textContent==='Select device');
 assert.ok(await p.locator('#devices').isVisible());assert.equal(await p.locator('#devices').inputValue(),'');
 assert.ok(await p.locator('#full').isDisabled());
 assert.deepEqual(errors,[]);
 await browser.close();console.log('PASS generic handset, brand-neutral setup, empty initial view, explicit selection for multiple devices.');
})().catch(e=>{console.error(e);process.exit(1)});

const {test}=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const vm=require('node:vm');
const html=fs.readFileSync(require('node:path').join(__dirname,'../web/index.html'),'utf8');
function setup(backend){
 const elements={};
 for(const id of ['buttonHintsToggle','buttonTooltip','message','count','empty','accountList','dialog','dialogTitle','dialogText','dialogOK','dialogCancel','dialogAlternative'])elements[id]={hidden:true,style:{},addEventListener(){}};
 const global={document:{querySelectorAll(){return []},addEventListener(){},getElementById:id=>elements[id]},useAccount:backend,getAccounts:async()=> '[]',MutationObserver:class {observe(){}},setTimeout,clearTimeout,setInterval:()=>0};
 // In WebView, window IS the global object. A separate window mock misses collisions.
 global.window=global;
 const context=vm.createContext(global);
 vm.runInContext(html.match(/<script>([\s\S]*?)<\/script>/)[1],context);
 assert.equal(context.useAccount,backend,'page must not overwrite the Go binding');
 return {elements,context,run:()=>vm.runInContext("handleApplyAccount('test-account')",context)};
}
const flush=()=>new Promise(r=>setImmediate(r));
test('confirmation closes; backend called once; success dialog dismisses',async()=>{
 let calls=0,finish;
 const h=setup((id,launch)=>{assert.equal(launch,true);assert.equal(id,'test-account');calls++;return new Promise(r=>finish=r)});
 const pending=h.run();
 assert.equal(calls,0);
 h.elements.dialogOK.onclick();
 assert.equal(h.elements.dialog.hidden,true);
 await flush();assert.equal(calls,1);
 await h.run();assert.equal(calls,1);
 finish('{"email":"test@example.com"}');await flush();
 assert.equal(h.elements.dialogTitle.textContent,'套用完成');
 assert.equal(h.elements.dialogOK.textContent,'關閉');
 assert.equal(h.elements.dialogCancel.hidden,true);
 h.elements.dialogOK.onclick();await pending;
 assert.equal(h.elements.dialog.hidden,true);
});
test('cancel does not call backend',async()=>{
 let calls=0;const h=setup(async()=>{calls++});const pending=h.run();h.elements.dialogCancel.onclick();await pending;assert.equal(calls,0);assert.equal(h.elements.dialog.hidden,true);
});
test('backend error shows dismissible failure dialog',async()=>{
 const h=setup(async()=>'{"error":"test failure"}');const pending=h.run();h.elements.dialogOK.onclick();await flush();assert.equal(h.elements.dialogTitle.textContent,'套用失敗');assert.equal(h.elements.dialogText.textContent,'test failure');h.elements.dialogOK.onclick();await pending;assert.equal(h.elements.dialog.hidden,true);
});

test('background apply completion closes confirmation and reports result',async()=>{
 let calls=0;const h=setup(async()=>{calls++;return '{"pending":true}'});
 const pending=h.run();h.elements.dialogOK.onclick();await flush();
 assert.equal(calls,1);assert.equal(h.elements.dialog.hidden,true);
 h.context.resolveApply({email:'test@example.com'});await flush();
 assert.equal(h.elements.dialogTitle.textContent,'套用完成');
 h.elements.dialogOK.onclick();await pending;
 assert.equal(h.context.resolveApply,null);
});


test('移除 DLG 取消不刪除；確認僅刪除一次並更新列表',async()=>{
 const h=setup(async()=>{});let calls=0,finish;
 h.context.deleteAccount=id=>{assert.equal(id,'test-account');calls++;return new Promise(r=>finish=r)};
 const run=()=>vm.runInContext("removeAccount('test-account')",h.context);
 let pending=run();assert.equal(h.elements.dialog.hidden,false);
 assert.equal(h.elements.dialogOK.textContent,'確認移除');assert.equal(calls,0);
 h.elements.dialogCancel.onclick();await pending;assert.equal(calls,0);
 pending=run();h.elements.dialogOK.onclick();await flush();assert.equal(calls,1);
 await run();assert.equal(calls,1);
 finish('{"ok":true}');await pending;
 assert.equal(h.elements.message.textContent,'帳號已移除。');
 assert.equal(h.elements.dialog.hidden,true);
});
test('移除失敗顯示錯誤且可重試',async()=>{
 const h=setup(async()=>{});h.context.deleteAccount=async()=>({error:'寫入失敗'});
 let pending=vm.runInContext("removeAccount('test-account')",h.context);
 h.elements.dialogOK.onclick();await pending;
 assert.equal(h.elements.message.textContent,'寫入失敗');
 pending=vm.runInContext("removeAccount('test-account')",h.context);
 assert.equal(h.elements.dialog.hidden,false);h.elements.dialogCancel.onclick();await pending;
});

test('套用後不啟動會傳入 false，完成對話框隱藏第三選項',async()=>{
 let calls=0;
 const h=setup(async(id,launch)=>{assert.equal(id,'test-account');assert.equal(launch,false);calls++;return {email:'test@example.com'}});
 const pending=h.run();
 assert.equal(h.elements.dialogCancel.hidden,false);
 assert.equal(h.elements.dialogOK.textContent,'套用後啟動');
 assert.equal(h.elements.dialogAlternative.hidden,false);
 assert.equal(h.elements.dialogAlternative.textContent,'套用後不啟動');
 h.elements.dialogAlternative.onclick();await flush();
 assert.equal(calls,1);
 assert.equal(h.elements.dialogTitle.textContent,'套用完成');
 assert.equal(h.elements.dialogAlternative.hidden,true);
 h.elements.dialogOK.onclick();await pending;
 assert.equal(h.elements.dialogAlternative.onclick,null);
});

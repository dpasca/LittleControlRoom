const test = require("node:test");
const assert = require("node:assert/strict");
const rows = require("./web/owner-boards.js");

function fixture() {
  const recorded_at = "2026-01-01T00:00:00Z";
  const receipt = {item_id:"prior",event_id:"event",review:"reviewed",delivery:"delivered"};
  return {
    boards:[{id:"a",title:"Archive",open_cards:[{id:"legacy",title:"Same title"}],receipts:[receipt]}],
    briefs:[{checkout_path:"/a",recorded_at,needs:{question:"Same title"}}],
    requests:[{id:"manual",route:"alt+w"}],
    followups:{items:[{id:"personal"}]},
    cards:[
      {id:"later",kind:"upcoming",due:recorded_at},
      {id:"normal",kind:"decision",title:"Same title",project:"/a"},
      {id:"urgent",kind:"review",impact:"release",project:"/a"},
      {id:"due",kind:"decision",due:recorded_at,project:"/a"},
      {id:"answered",kind:"decision",project:"/a",answer:{choices:["A"],comment:"Only if checked"}},
      {id:"withdrawn",kind:"review",closed:recorded_at}
    ]
  };
}

test("only answerable decisions and reviews reach the inbox, in priority order",()=>{
  const data=fixture();
  assert.deepEqual(rows(data,false).map(c=>c.id),["urgent","due","normal"]);
  data.boards[0].availability="unavailable";
  data.cards[1].answer={choices:["A"]};
  assert.deepEqual(rows(data,false).map(c=>c.id),["urgent","due"]);
  assert.deepEqual(rows({cards:null},false),[]);
});

test("history retains outcomes, conditions, receipts and upcoming items separately",()=>{
  const data=fixture();
  const history=rows(data,true);
  assert.equal(history.length,4);
  assert.equal(history.find(c=>c.id==="answered").answer.comment,"Only if checked");
  assert.ok(history.find(c=>c.kind==="receipt").label.includes("Reviewed"));
  assert.ok(history.some(c=>c.id==="withdrawn"));
  assert.ok(history.some(c=>c.id==="later"));
});

test("a legacy brief follows the exact historical receipt or card, never just a matching title",()=>{
  const data=fixture(), recorded_at=data.briefs[0].recorded_at;
  data.desk_links={"/a":{recorded_at,owner_card_id:"answered"}};
  assert.equal(rows(data,true).find(c=>c.briefs).id,"answered");
  data.desk_links["/a"].recorded_at="2026-01-02T00:00:00Z";
  assert.ok(!rows(data,true).some(c=>c.briefs));
  data.desk_links["/a"]={recorded_at,receipt:{board_id:"a",item_id:"prior",event_id:"event"}};
  assert.equal(rows(data,true).find(c=>c.briefs).kind,"receipt");
  data.boards[0].receipts[0].event_id="another";
  assert.ok(!rows(data,true).some(c=>c.briefs));
});

test("a desktop notification focuses the existing desk at the exact card",async()=>{
  let click,opened=[],focused=0,received=[];
  const clients={matchAll:async()=>[
    {url:"http://localhost:1234/boards-extra"},
    {url:"http://localhost:1234/boards#history",focus:()=>focused++,postMessage:(p,[port])=>{received.push(p.review);port.postMessage(p.review)}}
  ],openWindow:url=>opened.push(url)};
  require("node:vm").runInNewContext(require("node:fs").readFileSync(require.resolve("./web/owner-desk-sw.js"),"utf8"),
    {URL,MessageChannel:class {constructor(){this.port1={};this.port2={postMessage:data=>this.port1.onmessage({data})}}},setTimeout,clearTimeout,self:{clients,addEventListener:(name,fn)=>click=fn}});
  const press=async(tag="card_X")=>{let work;click({notification:{close(){},tag},waitUntil:p=>work=p});await work};
  await press();
  assert.equal(focused,1);
  assert.deepEqual(received,["card_X"]);
  assert.deepEqual(opened,[]);
  const ready=clients.matchAll;
  clients.matchAll=async()=>[{url:"http://localhost:1234/boards",postMessage(){}},...await ready()];
  await press();
  assert.equal(focused,2);
  clients.matchAll=async()=>[{url:"http://localhost:1234/boards",postMessage:(p,[port])=>setTimeout(()=>port.postMessage(p.review),700),focus:()=>focused++}];
  await press("control_17");
  assert.equal(focused,3);
  assert.deepEqual(opened,[]);
  clients.matchAll=async()=>[{url:"http://localhost:1234/boards",postMessage:(p,[port])=>port.postMessage(p.review),focus:async()=>{throw Error()}}];
  await press();
  assert.deepEqual(opened,["/boards#card_X"]);
  opened=[];
  clients.matchAll=async()=>[];
  await press();
  assert.deepEqual(opened,["/boards#card_X"]);
});

test("the desk acknowledges only a successfully displayed notification target",async()=>{
  let listener,fetchPage,poll,formDraft;
  const alerts=[],storage=new Map();
  const element=()=>({children:[],append(...items){this.children.push(...items)},
    replaceChildren(...items){this.children=items},setAttribute(){},scrollIntoView(){}});
  const desk=element(),issues=element(),events={},location={hash:"",pathname:"/boards"};
  const document={createElement:tag=>tag==="textarea"?(formDraft=element()):element(),querySelector:s=>s==="dialog"?null:s==="#desk"?desk:s==="#issues"?issues:s==="dialog,form:focus-within"?null:element(),
    getElementById:id=>desk.children.find(row=>row.id===id)};
  const serve=async()=>({ok:true,json:async()=>({cards:[{id:"card_X",project:"/demo",kind:"decision"}]})});
  fetchPage=serve;
  require("node:vm").runInNewContext(require("node:fs").readFileSync(require.resolve("./web/owner-boards.js"),"utf8"),{
    location,document,window:{Notification:{},addEventListener:(name,fn)=>events[name]=fn},Notification:{permission:"granted"},
    localStorage:{getItem:k=>storage.get(k),setItem:(k,v)=>storage.set(k,v),removeItem:k=>storage.delete(k)},
    navigator:{serviceWorker:{addEventListener:(name,fn)=>listener=fn,
      register:async()=>({active:true,showNotification:async(_,opts)=>alerts.push(opts.tag)})}},
    AbortSignal,setInterval:fn=>poll=fn,
    history:{replaceState:(_,__,url)=>location.hash=url},fetch:()=>fetchPage()
  });
  await new Promise(resolve=>setImmediate(resolve));
  let replies=[];
  const request=id=>listener({data:{review:id},ports:[{postMessage:id=>replies.push(id)}]});
  fetchPage=async()=>{throw Error("offline")};
  await request("card_X");
  assert.deepEqual(replies,[null]);
  fetchPage=serve;
  await request("card_missing");
  assert.deepEqual(replies,[null,null]);
  let release;
  fetchPage=()=>new Promise(resolve=>release=()=>resolve(serve()));
  const waiting=request("card_X");
  assert.deepEqual(replies,[null,null]);
  release();
  await waiting;
  assert.equal(location.hash,"#card_X");
  assert.deepEqual(replies,[null,null,"card_X"]);
  formDraft.value="unfinished";
  formDraft.oninput();
  const original=formDraft, originalRow=document.getElementById("card_X");
  let notes=[],open=true;
  fetchPage=async()=>({ok:true,json:async()=>({cards:[...open?[{id:"card_X",project:"/demo",kind:"decision",notes}]:[],{id:"card_Y",project:"/demo",kind:"decision"}],
    controls:[{id:17,title:"Confirm",project:"/demo"}]})});
  poll();
  await new Promise(resolve=>setImmediate(resolve));
  assert.deepEqual(alerts,["card_X","card_Y","control_17"]);
  assert.ok(document.getElementById("card_Y"));
  assert.ok(document.getElementById("control_17"));
  assert.equal(document.getElementById("card_X"), originalRow);
  assert.equal(original.value,"unfinished");
  notes=[{comment:"new condition",created:1}];
  poll();
  await new Promise(resolve=>setImmediate(resolve));
  const contains=(el,text)=>el.textContent?.includes(text)||el.children.some(child=>contains(child,text));
  assert.ok(contains(originalRow,"new condition"));
  open=false;
  originalRow.remove=()=>{desk.children=desk.children.filter(child=>child!==originalRow)};
  poll();
  await new Promise(resolve=>setImmediate(resolve));
  assert.ok(!document.getElementById("card_X"));
  assert.ok(contains(issues,"draft was not sent"));
  events.beforeunload({preventDefault:()=>assert.fail("withdrawn draft prompted on leave")});
  await request("control_17");
  assert.equal(location.hash,"#control_17");
  assert.equal(replies.at(-1),"control_17");
  await listener({data:{review:"card_Y",until:Date.now()-1},ports:[{postMessage:id=>replies.push(id)}]});
  assert.equal(replies.at(-1),null);
  assert.equal(location.hash,"#control_17");
});

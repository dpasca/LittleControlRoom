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
    {URL,MessageChannel:class {constructor(){this.port1={};this.port2={postMessage:data=>this.port1.onmessage({data})}}},setTimeout,self:{clients,addEventListener:(name,fn)=>click=fn}});
  const press=async()=>{let work;click({notification:{close(){},tag:"card_X"},waitUntil:p=>work=p});await work};
  await press();
  assert.equal(focused,1);
  assert.deepEqual(received,["card_X"]);
  assert.deepEqual(opened,[]);
  const ready=clients.matchAll;
  clients.matchAll=async()=>[{url:"http://localhost:1234/boards",postMessage(){}},...await ready()];
  await press();
  assert.equal(focused,2);
  clients.matchAll=async()=>[{url:"http://localhost:1234/boards",postMessage:(p,[port])=>port.postMessage(p.review),focus:async()=>{throw Error()}}];
  await press();
  assert.deepEqual(opened,["/boards#card_X"]);
  opened=[];
  clients.matchAll=async()=>[];
  await press();
  assert.deepEqual(opened,["/boards#card_X"]);
});

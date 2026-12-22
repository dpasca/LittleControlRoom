const test = require("node:test");
const assert = require("node:assert/strict");
const rows = require("./web/owner-boards.js");

function fixture() {
  return {
    boards: ["a","b"].map(id=>({
      id, title:id, project_path:"/"+id, availability:"online",
      open_cards:[{id:"item",title:"Same title",view_revision:"v1",url:"/"+id+"#item"}],
      receipts:[{item_id:"previous",event_id:"answered",review:"reviewed",delivery:"delivered"}]
    })),
    briefs:["a","b","c"].map(id=>({
      checkout_path:"/"+id,recorded_at:"2026-01-01T00:00:00Z",
      needs:{question:"Same title",recommendation:"Keep "+id,deadline:"2026-01-02T00:00:00Z"}
    })),
    cards:[{id:"native",title:"Same title",kind:"upcoming"}],
    requests:[]
  };
}

const boardLink=(board_id,item_id="item")=>({recorded_at:"2026-01-01T00:00:00Z",items:[{board_id,item_id,view_revision:"v1"}]});

test("only explicit pairs coalesce, retaining notes, destinations, other questions and offline status",()=>{
  const data=fixture();
  assert.equal(rows(data,false).length,6);
  data.desk_links={"/a":boardLink("a")};
  assert.equal(rows(data,false).length,5);
  data.desk_links["/b"]=boardLink("b");
  data.boards[1].availability="unavailable";
  const items=rows(data,false);
  assert.equal(items.length,4);
  assert.deepEqual(items.map(i=>i.kind),["board","board","brief","upcoming"]);
  assert.equal(items[0].url,"/a#item");
  assert.equal(items[1].briefs[0].needs.recommendation,"Keep b");
  assert.equal(items[1].label,"Last known unknown · Check source");
  assert.equal(items[2].project,"/c");
  assert.equal(rows(data,true).length,2);
  data.boards[1].open_cards[0].view_revision="v2";
  assert.equal(rows(data,false).length,5);
  data.boards[0].open_cards=[];
  assert.equal(rows(data,false).filter(i=>i.kind==="brief").length,3);
});

test("two reviews, one project board and three overlapping briefs give three decisions",()=>{
  const d=fixture();
  d.boards.pop();
  d.cards=["b","c"].map(id=>({id,project:"/"+id,kind:"decision",title:"Same title"}));
  assert.equal(rows(d,false).length,6);
  const recorded_at=d.briefs[0].recorded_at;
  d.desk_links={"/a":boardLink("a"),"/b":{recorded_at,owner_card_id:"b"},"/c":{recorded_at,owner_card_id:"c"}};
  const items=rows(d,false);
  assert.equal(items.length,3);
  assert.equal(items.find(c=>c.id==="b").briefs[0].needs.recommendation,"Keep b");
  d.briefs[1].recorded_at="2026-01-02T00:00:00Z";
  assert.equal(rows(d,false).length,4);
  d.cards[1].id="new-card";
  assert.equal(rows(d,false).length,5);
  d.cards[1].id="c";
  d.cards[1].project="/b";
  assert.equal(rows(d,false).length,5);
});

test("combined brief needs both destinations and preserves independent answers",()=>{
  const d=fixture();
  d.desk_links={"/a":boardLink("a")};
  d.desk_links["/a"].items.push(...boardLink("a","second").items);
  assert.equal(rows(d,false).length,6);
  d.boards[0].open_cards.push({id:"second",view_revision:"v1",title:"Other",url:"#second"});
  const items=rows(d,false);
  assert.deepEqual(items.filter(i=>i.briefs).map(i=>i.title),["Same title","Other"]);
  assert.equal(items.filter(i=>i.kind==="brief").length,2);
  d.boards[0].open_cards[1].view_revision="new";
  assert.equal(rows(d,false).filter(i=>i.kind==="brief").length,3);
});

test("personal actions keep source, age and deadline even beside an identical board title",()=>{
  const d=fixture();
  d.followups={state:"current",items:[{id:"item",title:"Same title",project_path:"/a",url:"http://127.0.0.1:1234/#today",since:"2025-12-01T00:00:00Z",due:"2026-01-01T12:00:00Z"}]};
  const [first]=rows(d,false);
  assert.equal(first.kind,"followup");
  assert.equal(first.url,d.followups.items[0].url);
  assert.equal(first.created,d.followups.items[0].since);
  assert.equal(rows(d,true).length,2);
  d.followups={state:"offline"};
  assert.equal(rows(d,false).length,6);
});

test("a confirmed older brief follows its answered review to history only",()=>{
  const d=fixture();
  d.cards=[{id:"native",kind:"decision",project:"/a",answer:{choices:["A"],comment:"Only if checked"}}];
  d.desk_links={"/a":{owner_card_id:"native",recorded_at:d.briefs[0].recorded_at}};
  assert.equal(rows(d,false).filter(c=>c.kind==="brief").length,2);
  const saved=rows(d,true).find(c=>c.native);
  assert.equal(saved.briefs[0].checkout_path,"/a");
  assert.equal(saved.answer.comment,"Only if checked");
  d.cards=[];
  assert.equal(rows(d,false).filter(c=>c.kind==="brief").length,3);
});

test("a paired review retains the original brief in History only while the exact receipt is visible",()=>{
  const d=fixture();
  const r={board_id:"a",item_id:"previous",event_id:"answered",url:"/a#original"};
  d.desk_links={"/a":{recorded_at:d.briefs[0].recorded_at,receipt:r}};
  assert.equal(rows(d,false).length,5);
  const history=rows(d,true);
  assert.equal(history.length,2);
  const entry=history.find(c=>c.url===r.url);
  assert.equal(entry.briefs[0].needs.recommendation,"Keep a");
  assert.equal(entry.title,d.briefs[0].needs.question);
  d.boards[0].availability="unavailable";
  assert.equal(rows(d,false).length,6);
  d.boards[0].availability="online";
  d.boards[0].receipts[0].review="canceled";
  assert.equal(rows(d,false).length,6);
  d.boards[0].receipts=[];
  assert.equal(rows(d,false).length,6);
});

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

test("only explicit pairs coalesce, retaining notes, destinations, other questions and offline status",()=>{
  const data=fixture();
  assert.equal(rows(data,false).length,6);
  data.brief_links={"/a":{board_id:"a",item_id:"item",view_revision:"v1"}};
  assert.equal(rows(data,false).length,5);
  data.brief_links["/b"]={board_id:"b",item_id:"item",view_revision:"v1"};
  data.boards[1].availability="unavailable";
  const items=rows(data,false);
  assert.equal(items.length,4);
  assert.deepEqual(items.map(i=>i.kind),["board","board","brief","upcoming"]);
  assert.equal(items[0].url,"/a#item");
  assert.equal(items[1].brief.needs.recommendation,"Keep b");
  assert.equal(items[1].label,"Last known unknown · Check source");
  assert.equal(items[2].project,"/c");
  assert.equal(rows(data,true).length,2);
  data.boards[1].open_cards[0].view_revision="v2";
  assert.equal(rows(data,false).length,5);
  data.boards[0].open_cards=[];
  assert.equal(rows(data,false).filter(i=>i.kind==="brief").length,3);
});

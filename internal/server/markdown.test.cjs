const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const vm = require("node:vm");

function element(tag) {
  return {
    tag, children: [], classList: {add() {}},
    append(...items) { this.children.push(...items); },
    replaceChildren(...items) { this.children = items; },
    setAttribute() {}, scrollIntoView() {},
  };
}
function nodes(node, tag) {
  return [node, ...(node.children || []).flatMap(child => nodes(child))].filter(n => !tag || n.tag === tag);
}
const text = node => nodes(node).map(n => n.textContent || "").join("");
function fixture() {
  const document = {createElement: element, createTextNode: textContent => ({tag:"text", textContent})};
  const context = vm.createContext({document, URL});
  vm.runInContext(fs.readFileSync(require.resolve("./web/markdown.js"), "utf8"), context);
  return context;
}

test("desk preserves single breaks, mobile keeps soft wrapping, code is literal", () => {
  const {lcrMarkdown} = fixture();
  const source = "# Preview\n**First**\r\nNext\n- One\n- Two\n\n1. `code`\n\n```js\n**literal**\n```";
  const desk = lcrMarkdown(element("div"), source, {lineBreaks:true, headingOffset:2});
  assert.deepEqual(desk.children.map(n=>n.tag), ["h3","p","ul","ol","pre"]);
  assert.equal(nodes(desk,"br").length, 1);
  assert.equal(nodes(desk,"li").length, 3);
  assert.equal(text(nodes(desk,"strong")[0]), "First");
  assert.deepEqual(nodes(desk,"code").map(text), ["code","**literal**"]);
  const mobile = lcrMarkdown(element("div"),source);
  assert.equal(mobile.children[0].tag, "h1");
  assert.equal(text(mobile.children[1]), "First Next");
  assert.equal(nodes(lcrMarkdown(element("div"), "a | b\n---|---\n1 | 2"),"td").length, 2);
});

test("hostile content stays text and only safe explicit links are clickable", () => {
  const {lcrMarkdown} = fixture();
  const source = [
    '<script>alert(1)</script>', '<img src=x onerror=alert(2)>',
    '[bad](javascript:alert(1))', '[bad](data:text/html,test)', '[bad](file:///private)',
    '[bad](//example.org)', '[bad](https://user:pass@example.org)', '[bad](JaVaScRiPt:1)',
    '[good](https://example.org/a_(b))', '<mailto:test@example.org>'
  ].join("\n");
  const result = lcrMarkdown(element("div"),source);
  assert.ok(text(result).includes("<script>alert(1)</script>"));
  assert.equal(nodes(result,"script").length + nodes(result,"img").length, 0);
  const links = nodes(result,"a");
  assert.deepEqual(links.map(a=>a.href), ["https://example.org/a_(b)","mailto:test@example.org"]);
  assert.ok(links.every(a => a.target === "_blank" && a.rel === "noopener noreferrer"));
  for (const raw of ["> ".repeat(100)+"end", "X".repeat(9000)]) {
    const body = lcrMarkdown(element("div"),raw);
    assert.equal(body.children[0].tag,"pre");
    assert.equal(text(body),raw);
  }
});

test("sign-in button only asks the host to show the bound page and never answers",async()=>{
  const ctx=fixture(), desk=element("main"), issues=element("aside");
  const card={id:"card_EXAMPLE",project:"/demo",kind:"decision",browser_sign_in:true,
    title:"Sign in",detail:"[Sign in](https://elsewhere.invalid)",
    questions:[{text:"Were you able to sign in?",options:["Signed in","Could not sign in"]}]};
  const calls=[];
  let release;
  Object.assign(ctx.document,{
    querySelector:s=>s==="#desk"?desk:s==="#issues"?issues:element("div"),
    getElementById:id=>desk.children.find(row=>row.id===id)
  });
  Object.assign(ctx,{
    location:{hash:"#card_EXAMPLE",pathname:"/boards"},history:{replaceState(){}},
    navigator:{},window:{addEventListener(){}},setInterval(){},AbortSignal,
    sessionStorage:{getItem(){throw Error("unexpected direct reply")}},
    fetch:async(url,params)=>{
      if(params.method!=="POST") return {ok:true,json:async()=>({cards:[card]})};
      calls.push([url,params.body,params.headers["X-LCR-Board"]]);
      return new Promise(resolve=>release=id=>resolve({ok:true,json:async()=>({id,shown:true})}));
    }
  });
  vm.runInContext(fs.readFileSync(require.resolve("./web/owner-boards.js"),"utf8"),ctx);
  await new Promise(resolve=>setImmediate(resolve));
  assert.equal(calls.length,0);
  assert.equal(nodes(desk,"a").some(a=>a.href.startsWith("https:")),false);
  const open=nodes(desk,"button").find(b=>text(b)==="Open browser");
  assert.ok(open,text(issues));
  const pending=open.onclick();
  await open.onclick();
  assert.equal(open.disabled,true);
  release("wrong");
  await pending;
  assert.match(text(desk),/Couldn’t show/);
  const retry=open.onclick();
  release(card.id);
  await retry;
  assert.match(text(desk),/Browser shown/);
  assert.equal(calls.length,2);
  for(const call of calls) assert.deepEqual(call,["/api/owner-cards/card_EXAMPLE/open-browser","{}","1"]);
  assert.deepEqual(nodes(desk,"input").map(r=>r.checked),[false,false]);
});

test("desk history formats details, outcome, brief and .md only, keeping owner text and receipts", async () => {
  const ctx = fixture(), desk = element("main"), issues = element("aside");
  const project="/fixture", raw="**Owner**\n- exactly as typed";
  const payload = {
    project_names:{[project]:"Preview Studio"},
    cards:[{project,id:"card_EXAMPLE",kind:"review",title:"Example",detail:"**Detail**",
      attachments:[{path:"file.MD"},{path:"file.txt"}],media:[{type:"text/plain"},{type:"text/plain"}],
      notes:[{created:1,comment:raw}],answer:{comment:raw},delivery:"failed",closed:"2026-01-03",outcome:"**Result**"}],
    briefs:[{checkout_path:project,recorded_at:"2026-01-01",now:"**Brief**",needs:{question:"Choose",options:["A","B"]}}],
    desk_links:{[project]:{owner_card_id:"card_EXAMPLE",recorded_at:"2026-01-01"}}
  };
  Object.assign(ctx.document, {
    querySelector:s=>s==="#desk"?desk:s==="#issues"?issues:element("div"),
    getElementById:id=>desk.children.find(row=>row.id===id),
    createElement(tag) {
      const node=element(tag);
      if (tag==="pre") node.replaceWith=next=>Object.assign(node,next);
      return node;
    }
  });
  Object.assign(ctx, {
    location:{hash:"#card_EXAMPLE",pathname:"/boards"},history:{replaceState(){}},
    navigator:{},window:{addEventListener(){}},setInterval(){},AbortSignal,
    fetch:async url=>({ok:true,json:async()=>url.endsWith("inbox=1")?{cards:[]}:payload,text:async()=>"**Attachment**"})
  });
  vm.runInContext(fs.readFileSync(require.resolve("./web/owner-boards.js"), "utf8"),ctx);
  await new Promise(resolve=>setImmediate(resolve));
  const rendered=nodes(desk);
  assert.deepEqual(nodes(desk,"strong").map(text),["Attachment","Detail","Brief","Result"]);
  assert.equal(text(nodes(desk,"pre")[0]),"**Attachment**");
  assert.deepEqual(rendered.filter(n=>n.className==="prose").map(text),[raw,raw]);
  const top = text(rendered.find(n=>n.className==="top"));
  assert.match(top,/Preview Studio/);
  assert.doesNotMatch(top,/failed/);
  assert.match(text(rendered.find(n=>n.className==="receipt")),/Notification failed/);
});

test("desk replies are read-only, survive refresh, and clear only on an exact acknowledgement", async () => {
  const ctx=fixture(), desk=element("main"), replies=element("section"), issues=element("aside");
  const controls={"#desk":desk,"#replies":replies,"#issues":issues,"#refresh":element("button")};
  const item={id:"card_EXAMPLE",project:"/demo",title:"Preview",outcome:"**Both sizes** are included.",closed:"2027-01-02T00:04:00Z"};
  const payload={cards:[],project_names:{"/demo":"Preview Studio"},replies:[item]};
  const writes=[];
  let release;
  const tick=()=>new Promise(resolve=>setImmediate(resolve));
  replies.querySelector=tag=>nodes(replies,tag)[0];
  Object.assign(ctx.document,{
    querySelector:s=>controls[s]||element("div"),
    getElementById:id=>nodes(replies).find(n=>n.id===id),
    createElement(tag){
      const el=element(tag);
      el.remove=()=>{replies.children=replies.children.filter(child=>child!==el)};
      return el;
    }
  });
  Object.assign(ctx,{
    location:{hash:"",pathname:"/boards"},history:{replaceState(){}},
    navigator:{},window:{addEventListener(){}},setInterval(){},AbortSignal,
    fetch:async(url,options)=>{
      if(options.method!=="POST") return {ok:true,json:async()=>payload};
      writes.push([url,options.body,options.headers["X-LCR-Board"]]);
      return new Promise(resolve=>release=id=>resolve({ok:true,json:async()=>({seen:true,id})}));
    }
  });
  vm.runInContext(fs.readFileSync(require.resolve("./web/owner-boards.js"),"utf8"),ctx);
  await tick();
  await controls["#refresh"].onclick();
  assert.equal(writes.length,0);
  assert.equal(replies.hidden,false);
  assert.match(text(replies),/No answer needed/);
  assert.match(text(replies),/Preview Studio/);
  assert.equal(text(nodes(replies,"strong")[0]),"Both sizes");
  assert.equal(nodes(replies,"a")[0].href,"#card_EXAMPLE");
  assert.equal(nodes(replies,"form").length,0);
  assert.equal(nodes(desk,"article").length,0);
  const mark=nodes(replies,"button")[0];
  assert.equal(text(mark),"Mark as read");
  const pending=mark.onclick();
  await mark.onclick();
  assert.deepEqual(writes,[["/api/owner-cards/card_EXAMPLE/reply-seen","{}","1"]]);
  release("card_OTHER");
  await pending;
  assert.equal(replies.hidden,false);
  assert.match(text(replies),/Try again/);
  const retry=mark.onclick();
  release(item.id);
  await retry;
  assert.equal(replies.hidden,true);
  await controls["#refresh"].onclick();
  assert.equal(replies.hidden,true);
  assert.equal(writes.length,2);
});

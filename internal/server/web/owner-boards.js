"use strict";
(() => {
  const $ = selector => document.querySelector(selector);
  const drafts = new Map();
  let data = {cards:[],boards:[],requests:[],briefs:[]}, selected = "", historyMode = false, busy = false, lastSuccess;
  const node = (tag, text, cls) => {
    const el = document.createElement(tag);
    if (text != null) el.textContent = text;
    if (cls) el.className = cls;
    return el;
  };
  const button = (label, fn) => {
    const el = node("button", label);
    el.type = "button";
    el.onclick = fn;
    return el;
  };
  const local = date => new Date(date).toLocaleString(undefined, {
    weekday:"short", month:"short", day:"numeric", hour:"2-digit", minute:"2-digit"
  });
  const source = card => card.project.split("/").pop();
  const opened = card => card.closed ? "Closed" : card.answer ? "Answered" : "Open";
  function preview(c, asset, index) {
    const figure = node("figure");
    const url = "/api/owner-cards/" + c.id + "/media/" + index;
    const mime = c.media[index].type;
    const failed = () => figure.replaceChildren(node("p", "Preview unavailable or changed. Request an updated version.", "problem"));
    if (mime.startsWith("video/")) {
      const video = node("video");
      video.controls = video.playsInline = true;
      video.preload = "metadata";
      video.setAttribute("aria-label",asset.caption);
      video.onerror = failed;
      video.src = url;
      figure.append(video);
    } else if (mime.startsWith("image/")) {
      const img = node("img");
      img.alt = asset.caption;
      img.onerror = failed;
      img.src = url;
      const zoom = button("", () => {
        const dialog = node("dialog");
        const close = button("Close", () => dialog.close());
        dialog.onclose = () => dialog.remove();
        dialog.append(close, img.cloneNode(), node("p", asset.caption));
        document.body.append(dialog);
        dialog.showModal();
      });
      zoom.className = "zoom";
      zoom.setAttribute("aria-label", "Enlarge " + asset.caption);
      zoom.append(img);
      figure.append(zoom);
    } else {
      const pre = node("pre", "Loading…");
      figure.append(pre);
      fetch(url).then(res => {if (!res.ok) throw Error(); return res.text();})
        .then(text => {pre.textContent = text;}).catch(failed);
    }
    figure.append(node("figcaption", asset.caption));
    return figure;
  }

  const link = (label,url) => {
    const a = node("a",label+" ↗");
    a.href=url;
    a.target="_blank";
    a.rel="noreferrer";
    return a;
  };
  const byTime = date => Date.parse(date) || Infinity;
  const visibleDate = date => date ? local(date) : "unknown";
  const finished = c => !!(c.answer || c.closed);
  const rank = c => c.kind==="upcoming" ? 4 : c.impact ? 0 : c.due ? 1 : c.kind==="brief" ? 3 : 2;
  function rows(data,historyMode) {
    const cards = data.cards.map(c=>{
      const waiting = data.cards.find(x=>x.depends_on===c.id && !finished(x) && x.kind==="upcoming" && x.impact);
      return {...c,native:true,impact:c.impact || waiting?.impact};
    });
    const result=cards.filter(c=>finished(c)===historyMode);
    const receipts=new Map();
    for(const b of data.boards) {
      for(const r of b.receipts||[]) {
        const key=JSON.stringify([b.id,r.item_id,r.event_id]);
        const row={
          ...r, project:b.title, kind:"receipt", id:key,
          created:r.reviewed_at || r.requested_at, label:receipt(r)
        };
        if(historyMode) result.push(row);
        if(b.availability==="online" && r.delivery==="delivered" && r.review==="reviewed") receipts.set(key,row);
      }
      if(!historyMode) for(const c of b.open_cards) {
        result.push({
          project:b.title,kind:"board",id:JSON.stringify([b.id,c.id]),
          title:c.title===c.id?"Review "+b.title+" item "+c.id:c.title,
          label:b.availability==="online" ? "Project board · "+c.id : "Last known "+visibleDate(b.last_seen_at)+" · Check source",
          url:c.url, board:b.id, item:c.id, revision:c.view_revision, checkout:b.project_path
        });
      }
    }
    // Only fold a brief if every host-bound destination is in this snapshot.
    for(const b of data.briefs) {
      const ref=data.desk_links?.[b.checkout_path];
      if(ref && ref.recorded_at===b.recorded_at) {
        if(ref.receipt) {
          const r=ref.receipt;
          const row=receipts.get(JSON.stringify([r.board_id,r.item_id,r.event_id]));
          if(row) {
            (row.briefs ||= []).push(b);
            row.title=b.needs.question;
            row.url=r.url;
            continue;
          }
        }
        const matches=ref.owner_card_id
          ? [cards.find(c=>c.project===b.checkout_path && c.id===ref.owner_card_id)]
          : (ref.items||[]).map(i=>result.find(c=>c.kind==="board" && c.board===i.board_id &&
              c.item===i.item_id && c.revision===i.view_revision));
        if(matches.length && matches.every(Boolean)) {
          for(const c of matches) {
            (c.briefs ||= []).push(b);
            if(byTime(b.needs.deadline)<byTime(c.due)) c.due=b.needs.deadline;
            if(!c.native && matches.length===1 && c.checkout===b.checkout_path) {
              c.title=b.needs.question;
              c.created=b.recorded_at;
            }
          }
          continue;
        }
      }
      if(!historyMode) result.push({
        kind:"brief",project:b.checkout_path,title:b.needs.question,id:JSON.stringify([b.checkout_path,b.recorded_at]),
        created:b.recorded_at,due:b.needs.deadline,brief:b,
        label:"Director brief · "+(b.newer_session || b.git_changed || b.needs_status==="unverified" ? "Verify current state" : "Check in chat")
      });
    }
    if(historyMode) return result.sort((a,b)=>byTime(b.closed||b.answered||b.created)-byTime(a.closed||a.answered||a.created));
    for(const item of data.followups?.items||[]) result.push({
      kind:"followup",id:"followup-"+item.id,project:item.project_path,title:item.title,
      created:item.since,due:item.due,url:item.url,label:"Personal follow-up"
    });
    for(const b of data.requests) result.push({...b,kind:"request",id:"request-"+b.id,created:b.since,label:"Requires "+b.route});
    return result.sort((a,b)=>rank(a)-rank(b) || byTime(a.due)-byTime(b.due) || byTime(a.created)-byTime(b.created));
  }

  const receipt = r => {
    const states = {awaiting_review:"Awaiting director review",reviewed:"Reviewed",canceled:"Canceled",unknown:"Review unknown"};
    return (states[r.review] || r.review)+" · Notification "+(r.delivery||"unknown").replaceAll("_"," ");
  };

  // Exercise the same projection in Node without starting a browser.
  if(typeof document === "undefined") {
    module.exports = rows;
    return;
  }
  const desk = $("#desk"), sync = $("#sync"), issues = $("#issues");

  function show(id="", past=false) {
    if(busy) return;
    const requested = data.cards.find(c=>c.id===id);
    historyMode=requested ? finished(requested) : past;
    $("#open").setAttribute("aria-pressed",!historyMode);
    $("#history").setAttribute("aria-pressed",historyMode);
    const items=rows(data,historyMode);
    const chosen=items.find(c=>c.id===id) || (!past && items.find(c=>c.native && c.kind!=="upcoming"));
    selected=chosen?.id || "";
    history.replaceState(null,"",requested ? "#"+requested.id : historyMode ? "#history" : location.pathname);
    desk.replaceChildren();
    if(id.startsWith("card_") && !requested) desk.append(node("p","That review is unavailable. Showing the current list.","warning"));
    if(!items.length) desk.append(node("p",historyMode ? "No history here yet." : "No open questions from the sources checked.","empty"));
    for(const c of items) {
      const row=node("article");
      const active=chosen===c;
      const meta=[source(c),c.label || (historyMode ? opened(c) : c.kind==="upcoming" ? "Upcoming" : "Review")];
      if(c.blocks) meta.unshift(c.blocks);
      if(historyMode && c.native && c.delivery) meta.push("Notification "+c.delivery);
      if(c.due) meta.push("Due "+local(c.due));
      else if(c.created) meta.push(local(c.closed||c.answered||c.created));
      if(active && c.native) {
        row.className="active";
        render(row,c,meta);
      } else {
        const summary=node("div",null,"summary");
        summary.append(node("strong",c.title),node("small",meta.join(" · ")));
        if(c.url) {
          for(const b of c.briefs||[]) summary.append(briefDetails(b));
          row.append(summary,link(historyMode ? "View source" : c.kind==="followup" ? "Open follow-up" : "Open board",c.url));
        }
        else if(c.kind==="request") row.append(summary,node("b",c.route));
        else {
          const toggle=button("",()=>{
            show(active ? "" : c.id,historyMode);
            if(!active) desk.querySelector(".active")?.scrollIntoView({block:"start"});
          });
          toggle.append(summary,node("span",active ? "Less ↑" : c.native ? "View →" : "Details →"));
          row.append(toggle);
          if(active) {
            row.className="active";
            const b=c.brief;
            row.append(node("p",b.now),node("p","Options · "+b.needs.options.join(" / ")),
              node("p","Recommendation · "+b.needs.recommendation),node("p","If unanswered · "+b.needs.default),
              node("small","Verify in the director’s "+b.provider+" chat · "+b.checkout_path+" · "+local(b.recorded_at)));
          }
        }
      }
      desk.append(row);
    }
  }

  function briefDetails(b) {
    const details=node("details"), n=b.needs;
    details.append(node("summary","Director’s brief · "+b.checkout_path.split("/").pop()),
      node("p",n.question),node("p",b.now),node("p","Options · "+n.options.join(" / ")),
      node("p","Recommendation · "+n.recommendation),node("p","If unanswered · "+n.default),
      node("small",local(b.recorded_at)+(n.deadline ? " · Due "+local(n.deadline) : "")));
    return details;
  }

  function render(viewer,c,meta) {
    const top=node("div",null,"top");
    top.append(node("b",meta.join(" · ")),link("Permalink","#"+c.id));
    viewer.append(top);
    const split=node("div",null,"split"), content=node("div");
    if(c.attachments?.length) {
      const gallery=node("div",null,"gallery");
      c.attachments.forEach((a,i)=>gallery.append(preview(c,a,i)));
      split.append(gallery);
    }
    content.append(node("h2",c.title),node("p",c.detail,"prose"));
    for(const b of c.briefs||[]) content.append(briefDetails(b));
    const parent=data.cards.find(p=>p.id===c.depends_on);
    if(parent) content.append(button("Linked review · "+parent.title+" · "+opened(parent)+" →",()=>show(parent.id)));
    for(const item of data.cards.filter(d=>d.depends_on===c.id && !d.closed)) {
      content.append(button("Linked · "+item.title+" →",()=>show(item.id)));
    }
    for(const note of c.notes||[]) {
      content.append(node("h3","Comment · "+local(note.created*1000)+" · "+(note.delivery||"unknown")),node("p",note.comment,"prose"));
    }
    if(c.answer) {
      (c.questions||[]).forEach((q,i)=>content.append(node("h3",q.text),node("p",c.answer.choices[i],"choice")));
      if(c.answer.comment) content.append(node("h3","Your comment"),node("p",c.answer.comment,"prose"));
      content.append(node("p","Saved "+local(c.answered)+" · Notification "+(c.delivery||"unknown")+(c.delivered?" "+local(c.delivered):""),"receipt"));
    }
    if(c.closed) content.append(node("h3","Outcome · "+local(c.closed)),node("p",c.outcome,"prose"));
    if(!finished(c)) content.append(formFor(c));
    split.append(content);
    viewer.append(split);
  }

  function formFor(c) {
    const form=node("form");
    const draft=drafts.get(c.id)||{choices:[],comment:""};
    const remember=()=>drafts.set(c.id,draft);
    (c.questions||[]).forEach((q,i)=>{
      const field=node("fieldset");
      field.append(node("legend",q.text));
      for(const option of q.options){
        const label=node("label"),radio=node("input");
        radio.type="radio";
        radio.name="question-"+i;
        radio.value=option;
        radio.required=true;
        radio.checked=draft.choices[i]===option;
        radio.onchange=()=>{draft.choices[i]=option;remember();};
        label.append(radio,node("span",option));
        if(q.recommended===option) label.append(node("small","Suggested"));
        field.append(label);
      }
      form.append(field);
    });
    const comment=node("textarea");
    comment.maxLength=4000;
    comment.value=draft.comment;
    comment.placeholder="Comment or add conditions…";
    comment.setAttribute("aria-label","Comment or conditions");
    comment.oninput=()=>{draft.comment=comment.value;remember();};
    const actions=node("div",null,"actions");
    const status=node("small","Comment sends feedback only. The question stays open.");
    status.setAttribute("role","status");
    const decision=!!c.questions?.length;
    if(c.kind!=="upcoming") {
      const submit=node("button",decision ? "Review answer…" : "Finish review…");
      submit.type="submit";
      actions.append(submit);
    }
    actions.append(button("Comment",()=>review(true)));
    form.append(comment,actions,status);
    form.onsubmit=e=>{e.preventDefault();review(false);};
    function review(note) {
      if(busy) return;
      if((note||!decision)&&!comment.value.trim()){
        status.textContent="Enter feedback first.";
        comment.focus();
        return;
      }
      const dialog=node("dialog");
      dialog.setAttribute("aria-label","Check response");
      const back=button("Back",()=>dialog.close());
      back.autofocus=true;
      dialog.append(node("small",source(c)+" · "+c.key),node("h2",c.title));
      if(!note) (c.questions||[]).forEach((q,i)=>dialog.append(node("h3",q.text),node("p",draft.choices[i],"choice")));
      if(comment.value) dialog.append(node("p",comment.value,"prose"));
      dialog.append(node("p",note ? "Feedback only. No choices will be sent." :
        "This response is final. Check the version, destination and conditions before sending.","warning"));
      const confirm=button(note ? "Send comment" : "Confirm response",()=>{
        dialog.close();
        save(note);
      });
      const controls=node("div",null,"actions");
      controls.append(back,confirm);
      dialog.append(controls);
      dialog.onclose=()=>dialog.remove();
      document.body.append(dialog);
      dialog.showModal();
    }
    async function save(note) {
      if(busy)return;
      busy=true;
      for(const el of form.elements) el.disabled=true;
      status.textContent="Saving…";
      const payload=note ? {comment:comment.value,sequence:(c.notes?.length||0)+1} : {...draft,notes_seen:c.notes?.length||0};
      try {
        const res=await fetch("/api/owner-cards/"+c.id+(note?"/comment":"/answer"),{
          method:"POST",headers:{"X-LCR-Board":"1","Content-Type":"application/json"},body:JSON.stringify(payload)
        });
        if(!res.ok) throw Error(await res.text());
        if(!(await res.json()).saved) throw Error("Save not confirmed. Refresh to check.");
      }catch(err){
        status.className="problem";
        status.textContent=err.message;
        for(const el of form.elements)el.disabled=false;
        busy=false;
        return;
      }
      drafts.delete(c.id);
      busy=false;
      status.textContent="Saved. Refresh to check delivery.";
      await load(note ? c.id : "",false,note ? "Comment saved. No vote recorded." : "Response saved. Track delivery in History.");
    }
    return form;
  }
  async function load(id="",past=false,notice="") {
    if(busy)return;
    busy=true;
    $("#refresh").disabled=true;
    sync.textContent="Refreshing…";
    try {
      const res=await fetch("/api/owner-cards?desk=1",{headers:{"X-LCR-Board":"1"},signal:AbortSignal.timeout(12000)});
      if(!res.ok)throw Error();
      const next=await res.json();
      const warnings=[];
      lastSuccess ||= {};
      for(const [key,name] of Object.entries({cards:"Reviews",briefs:"Director briefs",requests:"Human requests",boards:"Project boards"})){
        if(next[key]===undefined) {
          warnings.push(name+" unavailable. Last successful check "+(lastSuccess?.[key]||"unknown")+".");
          const allowed=new Set(next.retained_paths||[]);
          next[key]=data[key].filter(row=>allowed.has(row.checkout_path||row.project_path||row.project));
        } else {
          lastSuccess[key]=new Date().toLocaleTimeString();
        }

        next[key] ||= [];
      }
      for(const b of next.boards) if(b.availability!=="online"){
        warnings.push(b.title+" offline · Last successful check "+visibleDate(b.last_seen_at)+". Showing last known items.");
      }
      const feed=next.followups;
      if(feed?.state==="current") lastSuccess.followups=new Date().toLocaleTimeString();
      else if(feed) warnings.push("Personal follow-ups "+feed.state+" · Last successful check "+(lastSuccess.followups||"unknown")+". Check the original list.");
      else delete lastSuccess.followups;
      const before=JSON.stringify(data);
      for(const c of next.cards){
        if(finished(c)) drafts.delete(c.id);
        if(!c.closed && ["failed","expired"].includes(c.delivery)) warnings.push(c.title+" · Notification "+c.delivery+". Check History before contacting the director.");
      }
      data=next;
      issues.replaceChildren();
      if(notice)issues.append(node("p",notice,"choice"));
      for(const text of warnings)issues.append(node("p",text,"warning"));
      sync.textContent=(warnings.length ? "Partial coverage · " : "")+"Checked "+new Date().toLocaleTimeString();
      const sources=$("#sources");
      sources.replaceChildren(node("span",feed?.state==="current"
        ? "Check the original chat for chat-only questions and Palace for device status."
        : "Check Palace for personal tasks and device status, and chats for chat-only questions."));
      if(feed?.url) sources.append(link("Palace",feed.url));
      for(const b of data.boards) sources.append(link(b.title,b.url));
      busy=false;
      if(before!==JSON.stringify(data) || selected!==id || historyMode!==past || notice) show(id,past);
    }catch{
      sync.textContent="Refresh failed · Last successful check "+(lastSuccess?.cards||"unknown");
      issues.replaceChildren(node("p","Showing last known items. Check the connection and refresh before answering.","warning"));
    }finally{
      busy=false;
      $("#refresh").disabled=false;
    }
  }
  const target=()=>location.hash.startsWith("#card_") ? location.hash.slice(1) : "";
  $("#open").onclick=()=>show();
  $("#history").onclick=()=>show("",true);
  $("#refresh").onclick=()=>load(selected,historyMode);
  window.addEventListener("hashchange",()=>load(target(),location.hash==="#history"));
  window.addEventListener("beforeunload",event=>{if(drafts.size){event.preventDefault();event.returnValue=true;}});
  setInterval(()=>{
    if(document.hidden||document.querySelector("dialog,form:focus-within")||drafts.size||
       [...document.querySelectorAll("video")].some(v=>!v.paused)) return;
    load(selected,historyMode);
  },60000);
  load(target(),location.hash==="#history");
})();

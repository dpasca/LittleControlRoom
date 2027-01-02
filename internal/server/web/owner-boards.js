"use strict";
(() => {
  const $ = selector => document.querySelector(selector);
  const drafts = new Map();
  let data = {cards:[],boards:[],requests:[],briefs:[]}, selected = "", historyMode = false, busy = false, lastSuccess, pendingNavigation;
  const node = (tag, text, cls) => {
    const el = document.createElement(tag);
    if (text != null) el.textContent = text;
    if (cls) el.className = cls;
    return el;
  };
  const button = (label, fn) => Object.assign(node("button",label), {type:"button", onclick:fn});
  const local = date => new Date(date).toLocaleString(undefined, {
    weekday:"short", month:"short", day:"numeric", hour:"2-digit", minute:"2-digit"
  });
  const source = card => card.projectName || card.project.split("/").pop();
  const delivery = c => "Notification "+(c.delivery||"unknown");
  const opened = card => card.closed ? "Closed" : card.answer ? "Answered" : "Open";
  function markdown(text) {
    if (!globalThis.lcrMarkdown) return node("p",text,"prose");
    return globalThis.lcrMarkdown(node("div",null,"markdown-body"),text,{lineBreaks:true,headingOffset:2});
  }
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
        .then(text => {
          if (mime.startsWith("text/") && asset.path?.toLowerCase().endsWith(".md")) pre.replaceWith(markdown(text));
          else pre.textContent = text;
        }).catch(failed);
    }
    figure.append(node("figcaption", asset.caption));
    return figure;
  }

  const link = (label,url) => Object.assign(node("a",label+" ↗"),{
    href:url, target:url.startsWith("#") ? "_self" : "_blank", rel:"noreferrer"
  });
  const byTime = date => Date.parse(date) || Infinity;
  const finished = c => !!(c.answer || c.closed);
  const rank = c => c.impact ? 0 : c.due ? 1 : 2;
  function rows(data, historyMode) {
    const cards = (data.cards || []).map(c=>({...c, native:true, projectName:data.project_names?.[c.project]}));
    if (!historyMode) {
      return cards.filter(c=>!finished(c) && (c.kind==="decision" || c.kind==="review"))
        .sort((a,b)=>rank(a)-rank(b) || byTime(a.due)-byTime(b.due) || byTime(a.created)-byTime(b.created));
    }
    const result = cards.filter(c=>finished(c) || c.kind==="upcoming");
    for (const board of data.boards || []) {
      for (const r of board.receipts || []) {
        result.push({...r, project:board.title, kind:"receipt", id:JSON.stringify([board.id,r.item_id,r.event_id]),
          created:r.reviewed_at || r.requested_at, label:receipt(r)});
      }
    }
    // Preserve explicit historical context without guessing from titles or chat.
    for (const b of data.briefs || []) {
      const ref=data.desk_links?.[b.checkout_path];
      if (!ref || ref.recorded_at!==b.recorded_at) continue;
      const r=ref.receipt;
      const item=r ? result.find(c=>c.kind==="receipt" && c.id===JSON.stringify([r.board_id,r.item_id,r.event_id])) :
        result.find(c=>c.native && c.project===b.checkout_path && c.id===ref.owner_card_id);
      if (item) (item.briefs ||= []).push(b);
    }
    return result.sort((a,b)=>byTime(b.closed||b.answered||b.created)-byTime(a.closed||a.answered||a.created));
  }

  const receipt = r => {
    const states = {awaiting_review:"Awaiting director review",reviewed:"Reviewed",canceled:"Canceled",unknown:"Review unknown"};
    return (states[r.review] || r.review)+" · Notification "+(r.delivery||"unknown").replaceAll("_"," ");
  };

  // Exercise the same projection in Node without starting a browser.
  if(typeof document === "undefined") return module.exports = rows;
  let alerts;
  if ("serviceWorker" in navigator && "Notification" in window) {
    navigator.serviceWorker.addEventListener("message",async e=>{
      const id=e.data?.review;
      if(!deskTarget(id)) return;
      // A busy tab or a failed fetch lets the worker try another client.
      const ready=!busy && !document.querySelector("dialog") && await load(id,false,"",e.data.until);
      e.ports[0]?.postMessage(ready ? id : null);
    });
    const enable = async () => {
      alerts=await navigator.serviceWorker.register("/owner-desk-sw.js",{scope:"/boards"});
      await navigator.serviceWorker.ready;
    };
    if(Notification.permission==="granted") enable().catch(()=>{});
    else if(Notification.permission==="default"){
      const opt=button("Enable alerts",async()=>{
        if(await Notification.requestPermission()!=="granted") return opt.textContent="Alerts disabled";
        try {await enable();opt.remove();} catch {opt.textContent="Retry alerts";}
      });
      $("header").append(opt);
    }
  }
  const controlID=c=>"control_"+(c.key || c.id);
  const deskTarget=id=>id?.startsWith("card_")||id?.startsWith("control_");
  async function notify(batch) {
    if(!alerts?.active) return;
    const ids=rows(batch,false).map(c=>c.id);
    if(!batch.controls?.some(c=>!c.id) && !batch.requests?.some(c=>!c.id)) localStorage.removeItem("desk-alert-control_0");
    for(const control of batch.controls||batch.requests||[]) ids.push(controlID(control));
    for(const id of ids) {
      const key="desk-alert-"+id;
      if(localStorage.getItem(key)) continue;
      localStorage.setItem(key,"1");
      try {await alerts.showNotification("Review needed",{body:"Open your review desk",tag:id});}
      catch(err) {localStorage.removeItem(key);throw err;}
    }
  }
  const desk = $("#desk"), sync = $("#sync"), issues = $("#issues");

  const lostDraft=node("p","A draft was not sent. The question was resolved or is no longer available. ","warning");
  lostDraft.append(button("Dismiss",()=>lostDraft.remove()));
  const resetIssues=(...items)=>issues.replaceChildren(...(lostDraft.isConnected ? [lostDraft] : []),...items);

  function controlRow(control) {
    const row=node("article"), summary=node("div",null,"summary");
    row.id=controlID(control);
    const meta=[control.project && source(control), control.route];
    if(control.since && Date.parse(control.since)>0) {
      const minutes=Math.max(0,Math.floor((Date.now()-Date.parse(control.since))/60000));
      meta.push("Since "+local(control.since)+" · "+(minutes>=60 ? Math.floor(minutes/60)+"h "+minutes%60+"m" : minutes+"m"));
    }
    summary.append(node("strong","Action required · "+control.title),node("small",meta.filter(Boolean).join(" · ")));
    if(!control.id){row.append(summary);return row;}
    const open=button("Review in LCR",async()=>{
      if(open.disabled) return;
      open.disabled=true;
      try {
        const res=await fetch("/api/owner-controls/"+control.id+"/open",{
          method:"POST",headers:{"X-LCR-Board":"1","Content-Type":"application/json"},body:"{}"
        });
        if(!res.ok) throw Error(await res.text());
        summary.lastChild.textContent="Review requested · "+meta.filter(Boolean).join(" · ");
      } catch(err) {summary.lastChild.textContent=err.message;}
      finally {open.disabled=false;}
    });
    row.append(summary,open);
    return row;
  }

  // Only an explicit click acknowledges a reply. Refresh, history lookups,
  // and a second tab loading in the background must leave it unread.
  const replyStatus = new Map();
  function readAction(id) {
    const action=node("div",null,"actions");
    const status=node("span",null,"muted");
    status.setAttribute("role","status");
    const mark=button("Mark as read",async()=>{
      if(mark.disabled || replyStatus.get(id)==="saving" || replyStatus.get(id)==="read") return;
      replyStatus.set(id,"saving");
      paint();
      try {
        const res=await fetch("/api/owner-cards/"+id+"/reply-seen",{
          method:"POST",headers:{"X-LCR-Board":"1","Content-Type":"application/json"},
          body:"{}",signal:AbortSignal.timeout(12000)
        });
        if(!res.ok) throw Error();
        const receipt=await res.json();
        if(receipt.id!==id || !receipt.seen) throw Error();
        replyStatus.set(id,"read");
      } catch {
        replyStatus.set(id,"failed");
      }
      paint();
      // A refresh may have redrawn the row while the request was in flight.
      document.getElementById("seen_"+id)?.updateStatus();
      if(replyStatus.get(id)==="read") {
        document.getElementById("reply_"+id)?.remove();
        const section=$("#replies");
        section.hidden=!section.querySelector("article");
      }
    });
    function paint() {
      const state=replyStatus.get(id);
      mark.disabled=state==="saving" || state==="read";
      mark.hidden=state==="read";
      status.textContent=state==="failed" ? "Couldn’t confirm. Try again." :
        state==="read" ? "Read" : state==="saving" ? "Saving…" : "";
    }
    action.id="seen_"+id;
    action.updateStatus=paint;
    paint();
    action.append(mark,status);
    return action;
  }

  function showReplies(batch,past) {
    const section=$("#replies");
    const unread=past ? [] : (batch.replies || []).filter(r=>replyStatus.get(r.id)!=="read");
    section.hidden=!unread.length;
    if(!unread.length) {section.replaceChildren();return;}
    const heading=node("div",null,"reply-heading");
    heading.append(node("h2","Replies"),node("small","No answer needed"));
    const articles=unread.map(r=>{
      const row=node("article",null,"active reply");
      row.id="reply_"+r.id;
      const top=node("div",null,"top");
      top.append(node("b",(batch.project_names?.[r.project] || source(r))+" · "+local(r.closed)),link("Original card","#"+r.id));
      row.append(top,node("h3",r.title),markdown(r.outcome),readAction(r.id));
      return row;
    });
    section.replaceChildren(heading,...articles);
  }

  function show(id="", past=false) {
    const requested=data.cards.some(c=>c.id===id)||(!past && data.controls?.some(c=>controlID(c)===id));
    historyMode=past;
    $("#open").setAttribute("aria-pressed",!past);
    $("#history").setAttribute("aria-pressed",past);
    selected=requested ? id : "";
    history.replaceState(null,"",requested ? "#"+id : past ? "#history" : location.pathname);
    desk.replaceChildren();
    if(id && !requested) desk.append(node("p","This review is unavailable.","warning"));
    appendRows(data,past);
    if(selected) document.getElementById(selected)?.scrollIntoView({block:"start"});
  }

  function appendRows(batch,past) {
    showReplies(batch,past);
    const items=rows(batch,past), controls=past ? [] : batch.controls||[];
    const visible=new Set([...items.map(c=>c.id),...controls.map(controlID)]);
    for(const row of [...desk.children]) if(row.id && !visible.has(row.id)) row.remove();
    if(!past) for(const key of drafts.keys()) if(!visible.has(key)) {
      drafts.delete(key);
      if(!lostDraft.isConnected) issues.append(lostDraft);
    }
    for(const c of controls) if(!document.getElementById(controlID(c))) desk.append(controlRow(c));
    if(!items.length && !desk.childElementCount) desk.append(node("p",past ? "No history yet." : "No open questions for "+(batch.user||"user")+".","empty"));
    for(const c of items) {
      const current=!past && document.getElementById(c.id);
      if(current) {current.updateNotes(c.notes);continue;}
      const row=node("article");
      const meta=[source(c), c.label || (past ? opened(c) : c.kind==="review" ? "Review" : "Decision")];
      if(c.blocks) meta.unshift(c.blocks);
      if(past && c.delivery && !c.closed) meta.push(delivery(c));
      if(!past && c.due) meta.push("Due "+local(c.due));
      else if(c.created) meta.push(local(c.closed||c.answered||c.created));
      if(c.native && (!past || c.id===selected)) {
        row.className=c.id===selected?"active selected":"active";
        row.id=c.id;
        render(row,c,meta);
      } else {
        const summary=node("div",null,"summary");
        summary.append(node("strong",c.title),node("small",meta.join(" · ")));
        if(c.native) {
          const toggle=button("",()=>show(c.id,true));
          toggle.append(summary,node("span","View →"));
          row.append(toggle);
        } else {
          for(const b of c.briefs||[]) summary.append(briefDetails(b));
          row.append(summary);
          if(c.url) row.append(link("View record",c.url));
        }
      }
      desk.append(row);
    }
  }

  function briefDetails(b) {
    const details=node("details"), n=b.needs;
    details.append(node("summary","Director’s brief · "+b.checkout_path.split("/").pop()),
      markdown(n.question),markdown(b.now),markdown("Options · "+n.options.join(" / ")),
      markdown("Recommendation · "+n.recommendation),markdown("If unanswered · "+n.default),
      node("small",local(b.recorded_at)+(n.deadline ? " · Due "+local(n.deadline) : "")));
    return details;
  }

  function render(viewer,c,meta) {
    const top=node("div",null,"top");
    top.title=c.project;
    top.append(node("b",meta.join(" · ")),link("Permalink","#"+c.id));
    viewer.append(top);
    const split=node("div",null,"split"), content=node("div");
    if(c.attachments?.length) {
      const gallery=node("div",null,"gallery");
      c.attachments.forEach((a,i)=>gallery.append(preview(c,a,i)));
      split.append(gallery);
    }
    content.append(node("h2",c.title),c.browser_sign_in ? node("p",c.detail,"prose") : markdown(c.detail));
    if(c.browser_sign_in && !historyMode && !finished(c)) content.append(openSignIn(c.id));
    for(const b of c.briefs||[]) content.append(briefDetails(b));
    const parent=historyMode && data.cards.find(p=>p.id===c.depends_on);
    if(parent) content.append(button("Linked review · "+parent.title+" · "+opened(parent)+" →",()=>load(parent.id)));
    if(historyMode) for(const item of data.cards.filter(d=>d.depends_on===c.id && !d.closed)) {
      content.append(button("Linked · "+item.title+" →",()=>load(item.id)));
    }
    const notes=node("div");
    content.append(notes);
    viewer.updateNotes=(latest=[])=>{
      for(const note of latest.slice(notes.children.length/2)) notes.append(node("h3","Comment · "+local(note.created*1000)),node("p",note.comment,"prose"));
      c.notes=latest;
    };
    viewer.updateNotes(c.notes);
    if(c.answer) {
      (c.questions||[]).forEach((q,i)=>content.append(node("h3",q.text),node("p",c.answer.choices[i],"choice")));
      if(c.answer.comment) content.append(node("h3","Your comment"),node("p",c.answer.comment,"prose"));
      content.append(node("p","Saved "+local(c.answered)+" · "+delivery(c)+(c.delivered?" "+local(c.delivered):""),"receipt"));
    }
    if(c.closed) {
      if(!c.answer && c.delivery) content.append(node("p",delivery(c),"receipt"));
      content.append(node("h3",(c.reply?"Reply":"Outcome")+" · "+local(c.closed)),markdown(c.outcome));
      if(c.reply && data.unread_reply_ids?.includes(c.id)) content.append(readAction(c.id));
    }
    if(!historyMode && !finished(c)) content.append(formFor(c));
    split.append(content);
    viewer.append(split);
  }

  function openSignIn(id) {
    const actions=node("div",null,"actions");
    const status=node("span","Sign in there, then answer below.","muted");
    status.setAttribute("role","status");
    const open=button("Open browser",async()=>{
      if(open.disabled || busy) return;
      open.disabled=true;
      status.textContent="Checking the original page…";
      try {
        const res=await fetch("/api/owner-cards/"+id+"/open-browser",{
          method:"POST",headers:{"X-LCR-Board":"1","Content-Type":"application/json"},
          body:"{}",signal:AbortSignal.timeout(12000)
        });
        if(!res.ok) throw Error();
        const receipt=await res.json();
        if(receipt.id!==id || receipt.shown!==true) throw Error();
        status.className="muted";
        status.textContent="Browser shown. Sign in there, then answer below.";
      } catch {
        status.className="problem";
        status.textContent="Couldn’t show the original page. Retry or choose Could not sign in.";
      } finally {open.disabled=false;}
    });
    actions.append(open,status);
    return actions;
  }

  function formFor(c) {
    const form=node("form");
    let fromChat=false;
    if(!c.browser_sign_in && !drafts.has(c.id) && c.id===selected) {
      let transfer;
      try {transfer=sessionStorage.getItem("lcr-review-reply");} catch { /* storage disabled */ }
      if(transfer) {
        sessionStorage.removeItem("lcr-review-reply");
        const incoming=JSON.parse(transfer);
        if(incoming.id===c.id && incoming.notes===(c.notes?.length||0)){
          // Only an exact enumerated value can fill an option. No inference.
          const single=c.questions?.length===1 && c.questions[0].options.includes(incoming.text);
          fromChat=single||(!c.questions?.length&&incoming.text.trim());
          drafts.set(c.id,{choices:single?[incoming.text]:[],comment:single?"":incoming.text});
        }
      }
    }
    const draft=drafts.get(c.id)||{choices:[],comment:""};
    const remember=()=>draft.comment || draft.choices.some(Boolean) ? drafts.set(c.id,draft) : drafts.delete(c.id);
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
    actions.append(node("button",decision ? "Review answer…" : "Finish review…"),button("Comment",()=>review(true)));
    form.append(comment,actions,status);
    form.onsubmit=e=>{e.preventDefault();review(false);};
    function review(note) {
      if(busy) return;
      if((note||!decision)&&!comment.value.trim()){
        status.textContent="Enter feedback first.";
        comment.focus();
        return;
      }
      const dialog=node("dialog"), seen=c.notes.length;
      dialog.setAttribute("aria-label","Check response");
      const back=button("Back",()=>dialog.close());
      back.autofocus=true;
      dialog.append(node("small",source(c)+" · "+c.key),node("h2",c.title));
      if(c.projectName) dialog.append(node("small",c.project));
      if(!note) (c.questions||[]).forEach((q,i)=>dialog.append(node("h3",q.text),node("p",draft.choices[i],"choice")));
      if(comment.value) dialog.append(node("p",comment.value,"prose"));
      dialog.append(node("p",note ? "Feedback only. No choices will be sent." :
        "This response is final. Check the version, destination and conditions before sending.","warning"));
      const confirm=button(note ? "Send comment" : "Confirm response",()=>{
        dialog.close();
        if(seen!==c.notes.length) return status.textContent="A new comment arrived. Review it before sending.";
        if(form.isConnected) save(note);
      });
      const controls=node("div",null,"actions");
      controls.append(back,confirm);
      dialog.append(controls);
      dialog.onclose=()=>dialog.remove();
      form.append(dialog);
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
      if(note) {draft.comment="";remember();}
      else drafts.delete(c.id);
      busy=false;
      status.textContent="Saved.";
      await load(note ? c.id : "",false,note ? "Comment saved. No vote recorded." : "Response saved.");
    }
    if(fromChat) queueMicrotask(()=>{if(form.isConnected && !document.querySelector("dialog"))review(false);});
    return form;
  }
  async function read(query) {
    const res=await fetch("/api/owner-cards?"+query,{headers:{"X-LCR-Board":"1"},signal:AbortSignal.timeout(12000)});
    if(!res.ok)throw Error();
    const next=await res.json();
    next.cards ||= [];
    return next;
  }
  async function load(id="",past=false,notice="",until) {
    if(busy){pendingNavigation={id,past};return;}
    busy=true;
    $("#refresh").disabled=true;
    sync.textContent="Refreshing…";
    try {
      let next=await read(past ? "desk=1" : "inbox=1");
      notify(next).catch(()=>{});
      if(id.startsWith("card_") && !past && !next.cards.some(c=>c.id===id)) {
        const archive=await read("desk=1");
        if(rows(archive,true).some(c=>c.id===id)){next=archive;past=true;}
      }
      if(until && Date.now()>=until) {sync.textContent="Alert opened elsewhere";return false;}
      const changed=JSON.stringify(data)!==JSON.stringify(next);
      data=next;
      lastSuccess=new Date().toLocaleTimeString();
      resetIssues();
      if(notice)issues.append(node("p",notice,"choice"));
      sync.textContent="Checked "+lastSuccess;
      if(changed || selected!==id || historyMode!==past || notice) show(id,past);
      if(!past && next.compatibility) {
        const batch=data;
        read("desk=1").then(old=>{
          if(data!==batch||historyMode) return;
          const pending=(old.boards||[]).flatMap(b=>b.open_cards||[]).filter(c=>!c.answer_saved);
          const briefs=(old.briefs||[]).filter(b=>!old.desk_links?.[b.checkout_path]);
          if(!pending.length && !briefs.length && !old.retained_paths?.length) return;
          desk.querySelector(".empty")?.remove();
          const warning=node("details");
          warning.open=true;
          warning.append(node("summary","Earlier requests awaiting migration"));
          for(const c of pending) warning.append(link(c.title,c.url));
          for(const b of briefs) warning.append(briefDetails(b));
          if(old.retained_paths?.length) warning.append(node("p","Legacy inventory incomplete. Refresh to retry."));
          issues.append(warning);
        }).catch(()=>{if(data===batch) issues.append(node("p","Could not check earlier requests.","warning"));});
      }
      return !pendingNavigation && id===selected && !!document.getElementById(id);
    }catch{
      sync.textContent="Refresh failed";
      resetIssues(node("p","Could not load questions. Last check "+(lastSuccess||"unknown")+". Refresh to retry.","warning"));
    }finally{
      busy=false;
      $("#refresh").disabled=false;
      if(pendingNavigation) {
        const pending=pendingNavigation;
        pendingNavigation=null;
        load(pending.id,pending.past);
      }
    }
  }
  const target=()=>deskTarget(location.hash.slice(1)) ? location.hash.slice(1) : "";
  $("#open").onclick=()=>load();
  $("#history").onclick=()=>load("",true);
  $("#refresh").onclick=()=>load(selected,historyMode);
  window.addEventListener("hashchange",()=>load(target(),location.hash==="#history"));
  window.addEventListener("beforeunload",event=>{if(drafts.size){event.preventDefault();event.returnValue=true;}});
  setInterval(()=>{
    if(busy) return;
    if(!document.querySelector("dialog,form:focus-within") && !drafts.size &&
       ![...document.querySelectorAll("video")].some(v=>!v.paused)) return load(selected,historyMode);
    const before=data;
    read("inbox=1").then(next=>{
      if(busy || before!==data) return;
      if(!historyMode) appendRows(next,false);
      sync.textContent="Checked for new items "+new Date().toLocaleTimeString();
      return notify(next);
    }).catch(()=>{sync.textContent="New item check failed";});
  },15000);
  load(target(),location.hash==="#history");
})();

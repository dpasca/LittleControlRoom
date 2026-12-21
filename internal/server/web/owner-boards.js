"use strict";
(() => {
  const $ = selector => document.querySelector(selector);
  const desk = $("#desk"), queue = $("#queue"), viewer = $("#viewer"), sync = $("#sync");
  const headers = {"X-LCR-Board": "1"};
  const labels = {decision: "Needs you", review: "For review", upcoming: "Upcoming", history: "History"};
  const drafts = new Map();
  const original = [...document.querySelectorAll(".original")];
  let cards = [], filter = "decision", selected = "", busy = false;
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
  const category = card => card.answer || card.closed ? "history" : card.kind;
  const source = card => card.project.split("/").pop();
  const opened = card => card.closed ? "Closed" : card.answer ? "Answered" : "Open";
  const grouped = kind => cards.filter(c => category(c) === kind);
  const count = kind => grouped(kind).length + (kind === "decision" ? original.length : 0);

  function show(id, kind) {
    if (busy) return;
    const requested = cards.find(c => c.id === id);
    filter = requested ? category(requested) : kind;
    const items = grouped(filter);
    if (filter !== "history") items.sort((a,b) => (Date.parse(a.due)||Infinity)-(Date.parse(b.due)||Infinity));
    const chosen = requested || items[0];
    selected = chosen?.id || "";
    const tabs = $("#filters");
    tabs.replaceChildren();
    for (const [key, title] of Object.entries(labels)) {
      const tab = button(title, () => show("", key));
      tab.append(node("span", count(key)));
      tab.setAttribute("aria-pressed", key === filter);
      tabs.append(tab);
    }
    queue.replaceChildren();
    for (const c of items) {
      const item = button("", () => {
        show(c.id, filter);
        if (window.innerWidth < 760) viewer.scrollIntoView({block:"start"});
      });
      item.setAttribute("aria-current", c.id === selected);
      item.append(node("small", source(c)), node("strong", c.title));
      const meta = filter === "history" ? opened(c) + " · " + local(c.closed || c.answered) :
        (c.due ? local(c.due) : local(c.created)) + (c.depends_on ? " · Linked" : "");
      item.append(node("span", meta));
      queue.append(item);
    }
    if (filter === "decision") {
      for (const link of original) {
        const item = node("a");
        item.href = link.href;
        item.append(node("small", link.closest("section").querySelector("h2").textContent),
          node("strong", link.textContent), node("span", "Open original board ↗"));
        queue.append(item);
      }
    }
    desk.classList.toggle("empty", !queue.children.length);
    viewer.replaceChildren();
    if (chosen) render(chosen);
    else {
      viewer.append(node("h2", queue.children.length ? "Review on the project board" : "No items here"),
        node("p", queue.children.length ? "Open a linked item to answer it on its original board." :
          "Directors can post decisions, previews and upcoming work with owner_card."));
    }
    if (location.hash !== "#boards" || id) history.replaceState(null, "", selected ? "#"+selected : location.pathname);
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
        .then(text => {pre.textContent = text;}).catch(failed);
    }
    figure.append(node("figcaption", asset.caption));
    return figure;
  }

  function render(c) {
    viewer.append(node("small", source(c)+"  /  "+opened(c)),node("h2",c.title));
    if (c.due) viewer.append(node("p","Due "+local(c.due),"due"));
    viewer.append(node("p", c.detail,"prose"));
    const parent = cards.find(p => p.id === c.depends_on);
    if (parent) {
      const link = button("Linked review · "+parent.title+" · "+opened(parent)+" →", () => show(parent.id, category(parent)));
      link.className = "linked";
      viewer.append(link);
    }
    for (const child of cards.filter(item => item.depends_on === c.id && !item.closed)) {
      const link = button("Linked item · "+child.title+" · "+source(child)+" →", () => show(child.id, category(child)));
      link.className = "linked";
      viewer.append(link);
    }
    if (c.attachments) {
      const gallery = node("div",null,"gallery");
      c.attachments.forEach((a,i) => gallery.append(preview(c,a,i)));
      viewer.append(gallery);
    }
    if (c.answer) {
      (c.questions || []).forEach((q,i) => viewer.append(node("h3",q.text),node("p",c.answer.choices[i],"choice")));
      if (c.answer.comment) viewer.append(node("h3","Your comment"),node("p",c.answer.comment,"prose"));
      viewer.append(node("p","Saved "+local(c.answered)+" · Notification "+(c.delivery || "unknown"),"receipt"));
    }
    if (c.closed) viewer.append(node("h3","Outcome · "+local(c.closed)),node("p",c.outcome,"prose"));
    if (!c.closed && !c.answer && c.kind !== "upcoming") viewer.append(formFor(c));
    const footer = node("footer", c.project);
    const link = node("a","Permalink");
    link.href="#"+c.id;
    footer.append(link);
    viewer.append(footer);
  }

  function formFor(c) {
    const form = node("form");
    const draft = drafts.get(c.id) || {choices:[],comment:""};
    const remember = () => drafts.set(c.id,draft);
    (c.questions || []).forEach((q,i) => {
      const field = node("fieldset");
      field.append(node("legend", q.text));
      for (const option of q.options) {
        const label = node("label");
        const radio = node("input");
        radio.type="radio";
        radio.name="question-"+i;
        radio.value=option;
        radio.required=true;
        radio.checked=draft.choices[i] === option;
        radio.onchange=() => {draft.choices[i]=option; remember();};
        label.append(radio, node("span",option));
        if (q.recommended === option) label.append(node("small","Suggested"));
        field.append(label);
      }
      form.append(field);
    });
    const comment = node("textarea");
    comment.id="comment";
    comment.maxLength=4000;
    comment.required=!c.questions?.length;
    comment.value=draft.comment;
    comment.placeholder="Add feedback or conditions for the director…";
    comment.oninput=()=>{draft.comment=comment.value;remember();};
    const title = node("label",comment.required ? "Your feedback" : "Comment (optional)");
    title.htmlFor=comment.id;
    const submit=node("button","Submit review");
    submit.type="submit";
    const status=node("p","Saves this response and notifies the originating director once. No automatic actions.","receipt");
    status.setAttribute("role","status");
    form.append(title,comment,status,submit);
    form.onsubmit=async event=>{
      event.preventDefault();
      if (busy) return;
      busy=true;
      for(const el of form.elements) el.disabled=true;
      status.textContent="Saving…";
      try {
        const res=await fetch("/api/owner-cards/"+c.id+"/answer",{
          method:"POST",headers:{...headers,"Content-Type":"application/json"},body:JSON.stringify(draft)
        });
        if(!res.ok) throw Error(await res.text());
        if(!(await res.json()).saved) throw Error("Save not confirmed. Refresh to check.");
      } catch(err) {
        status.className="problem";
        status.textContent=err.message;
        for(const el of form.elements) el.disabled=false;
        busy=false;
        return;
      }
      drafts.delete(c.id);
      busy=false;
      status.textContent="Saved. Check History for delivery.";
      await load(c.id);
    };
    return form;
  }

  async function load(id) {
    if(busy) return;
    busy=true;
    try {
      const res=await fetch("/api/owner-cards",{headers});
      if(!res.ok) throw Error();
      cards=(await res.json()).cards || [];
      busy=false;
      const missing=id && !cards.some(c=>c.id===id);
      sync.textContent=missing ? "Requested review unavailable" : "Updated "+new Date().toLocaleTimeString();
      if(missing) {viewer.replaceChildren(node("p","Review unavailable. Refresh to see the current queue."));queue.replaceChildren();return;}
      show(id,Object.keys(labels).find(count)||"decision");
    } catch {
      busy=false;
      sync.textContent="Unable to refresh. Check the local LCR connection.";
    }
  }
  const target=()=>location.hash.startsWith("#card_") ? location.hash.slice(1) : "";
  window.addEventListener("hashchange",()=>{if(target()) load(target());});
  window.addEventListener("beforeunload",event=>{if(drafts.size || busy){event.preventDefault();event.returnValue=true;}});
  load(target());
})();

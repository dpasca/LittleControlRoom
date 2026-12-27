#!/bin/bash
# Upgrade a synthetic profile in isolation with the actual previous Store.Open.
set -euo pipefail
base=$(git rev-parse --verify "${1:-v0.8.12}^{commit}")
candidate=$(git rev-parse HEAD)
root=$(mktemp -d /private/tmp/lcr-desk-upgrade.XXXXXXXX)
trap 'python3 -c "import shutil,sys;shutil.rmtree(sys.argv[1])" "$root"' EXIT
export GOPATH="$(go env GOPATH)" GOMODCACHE="$(go env GOMODCACHE)" GOCACHE="$(go env GOCACHE)"
export HOME="$root/profile" CODEX_HOME="$root/profile/.codex" OPENCODE_HOME="$root/profile/.local/share/opencode"
mkdir -p "$HOME/demo"
cat > "$HOME/config.toml" <<EOF
privacy_mode = true
mobile_enabled = false
[[owner_boards]]
id = "test"
title = "Archive"
project_path = "$HOME/demo"
url = "http://127.0.0.1:1"
EOF
for rev in "$base" "$candidate"; do
  mkdir "$root/$rev"
  git archive "$rev" go.mod go.sum internal | tar -xf - -C "$root/$rev"
done
cat > "$root/$base/fixture.go" <<'GO'
package main
import("context";"os";"time";"lcroom/internal/store";"lcroom/internal/model";"lcroom/internal/ownerboard";"encoding/json")
func check(err error){if err!=nil{panic(err)}}
func main(){
 ctx:=context.Background()
 home:=os.Getenv("HOME")
 p:=home+"/demo"
 st,err:=store.Open(home+"/profile.sqlite");check(err)
 defer st.Close()
 check(st.UpsertProjectState(ctx,model.ProjectState{Path:p,Name:"Example",InScope:true,PresentOnDisk:true,UpdatedAt:time.Now()}))
 check(st.BindEngineerSession(ctx,p,model.SessionSourceClaudeCode,"key","fixture"))
 check(st.SaveOwnerBoardObservation(ctx,"test","original",store.OwnerBoardObservation{LastCheckedAt:time.Now(),LastSeenAt:time.Now(),Cards:[]ownerboard.Card{{ID:"old",Title:"Archive",AnswerSaved:true}}}))
 text:=model.ProjectBriefText{Goal:"Choose",Now:"Ready",Next:"Verify",Needs:&model.ProjectBriefNeeds{Question:"Proceed?",Options:[]string{"Yes","No"},Recommendation:"Yes",Default:"Wait"}}
 raw,err:=json.Marshal(map[string]any{"Text":text,"Provider":"claude_code","SessionID":"fixture","Family":p});check(err)
 _,err=st.UpsertProjectBrief(ctx,store.ProjectBriefRow{CheckoutPath:p,RecordedAt:time.Now(),Payload:raw});check(err)
}
GO
# Deployments newer than the last release also have native answers.
if [[ -f "$root/$base/internal/store/owner_cards.go" ]]; then
  cat > "$root/$base/native.go" <<'GO'
package main
import("context";"os";"lcroom/internal/store";"lcroom/internal/model";"lcroom/internal/ownerboard";"encoding/json")
func main(){
 ctx:=context.Background()
 home:=os.Getenv("HOME")
 p:=home+"/demo"
 st,err:=store.Open(home+"/profile.sqlite");check(err)
 defer st.Close()
 spec:=ownerboard.Spec{Title:"Archived question",Kind:"decision",Detail:"Synthetic example",Key:"archive",Questions:[]ownerboard.Question{{Text:"Confirm?",Options:[]string{"Yes","No"}}}}
 out,err:=st.ManageOwnerCard(ctx,p,model.SessionSourceClaudeCode,"key",ownerboard.Request{Action:"post",Card:&spec},false);check(err)
 id:=out["id"].(string)
 check(st.CommentOwnerCard(ctx,id,"Keep the original",1))
 check(st.AnswerOwnerCard(ctx,id,ownerboard.Answer{Choices:[]string{"No"},NotesSeen:1,Comment:"Hold for review"}))
 card,err:=st.OwnerCard(ctx,id);check(err)
 raw,err:=json.Marshal(card);check(err)
 check(os.WriteFile(home+"/saved",raw,0600))
}
func check(err error){if err!=nil{panic(err)}}
GO
fi
cat > "$root/$candidate/internal/server/upgrade_fixture_test.go" <<'GO'
package server
import("testing";"os";"bytes";"encoding/json";"lcroom/internal/model";"lcroom/internal/config";"lcroom/internal/store";"lcroom/internal/service";"lcroom/internal/events";"lcroom/internal/ownerboard")
func TestPreviousProfile(t *testing.T){
 home:=os.Getenv("HOME")
 ctx:=t.Context()
 file:=home+"/config.toml"
 for i,name:=range []string{"","Alex",""}{
 cfg,err:=config.Parse("tui",[]string{"--config",file})
 if err!=nil{t.Fatal(err)}
 if i!=0{
 settings:=config.EditableSettingsFromAppConfig(cfg)
 settings.UserName=name
 if err=config.SaveEditableSettings(file,settings);err!=nil{t.Fatal(err)}
 cfg,err=config.Parse("tui",[]string{"--config",file});if err!=nil{t.Fatal(err)}
 }
 if cfg.UserName!=name||!cfg.PrivacyMode||cfg.MobileEnabled||len(cfg.OwnerBoards)!=1||cfg.OwnerBoards[0].ID!="test"{t.Fatal("settings lost")}
 st,err:=store.Open(home+"/profile.sqlite");if err!=nil{t.Fatal(err)}
 observation,err:=st.GetOwnerBoardObservation(ctx,"test","original")
 if err!=nil||len(observation.Cards)!=1||!observation.Cards[0].AnswerSaved{t.Fatal("history lost",err)}
 s:=New(service.New(cfg,st,events.NewBus(),nil))
 if err=s.migrateDesk(ctx);err!=nil{t.Fatal(err)}
 cards,err:=st.OwnerCards(ctx,[]string{home+"/demo"})
 if err!=nil{t.Fatal(err)}
 if before,err:=os.ReadFile(home+"/saved");err==nil {
    var original ownerboard.Entry
    if err=json.Unmarshal(before,&original);err!=nil {t.Fatal(err)}
    if i==0 {
      // An unclosed answer makes a second brief from that author ambiguous.
      if len(cards)!=1 || cards[0].ID!=original.ID {t.Fatal("ambiguous migration")}
      unchanged,err:=json.Marshal(cards[0]);if err!=nil||!bytes.Equal(unchanged,before){t.Fatal("answer changed on first open")}
      if _,err=st.ManageOwnerCard(ctx,home+"/demo",model.SessionSourceClaudeCode,"key",ownerboard.Request{Action:"close",ID:original.ID,Outcome:"Synthetic hold verified"},false);err!=nil {t.Fatal(err)}
      if err=s.migrateDesk(ctx);err!=nil{t.Fatal(err)}
      cards,err=st.OwnerCards(ctx,[]string{home+"/demo"});if err!=nil{t.Fatal(err)}
    }
    if len(cards)!=2{t.Fatal("expected saved and migrated questions")}
    if cards[0].ID==original.ID{cards[0],cards[1]=cards[1],cards[0]}
    if cards[1].Closed.IsZero()||cards[1].Outcome!="Synthetic hold verified"{t.Fatal("outcome lost")}
    cards[1].Closed,cards[1].Outcome=original.Closed,original.Outcome
    after,err:=json.Marshal(cards[1]);if err!=nil||!bytes.Equal(before,after){t.Fatal("prior review, answer or note changed",err)}
    cards=cards[:1]
 }else if !os.IsNotExist(err){t.Fatal(err)}
 if len(cards)!=1{t.Fatalf("expected one question, got %d",len(cards))}
 if i==0{
 if os.Getenv("LCR_DESK_LOAD")=="1" { checkDeskLoad(t,st,cfg,home+"/demo",home+"/profile.sqlite") }
 if err=st.AnswerOwnerCard(ctx,cards[0].ID,ownerboard.Answer{Choices:[]string{"No"},Comment:"Defer"});err!=nil{t.Fatal(err)}
 }else if cards[0].Answer==nil||cards[0].Answer.Comment!="Defer"{t.Fatal("answer lost")}
 if err=st.Close();err!=nil{t.Fatal(err)}
 }
}
GO
(cd "$root/$base" && go run -p 1 fixture.go)
if [[ -f "$root/$base/native.go" ]]; then
 (cd "$root/$base" && go run -p 1 native.go)
fi
(cd "$root/$candidate" && go test -p 1 -v -count=1 -run '^TestPreviousProfile$' ./internal/server)

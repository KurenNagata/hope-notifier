package main

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeItems struct {
	courses   []Course
	assigns   []Item
	quizzes   []Item
	submitted map[int]bool // 課題 ID
	attempted map[int]bool // 小テスト ID

	coursesErr error // 非 nil なら EnrolledCourses が失敗する
	calls      int   // EnrolledCourses を呼んだ回数
}

func (f *fakeItems) EnrolledCourses(context.Context, int) ([]Course, error) {
	f.calls++
	if f.coursesErr != nil {
		return nil, f.coursesErr
	}
	return f.courses, nil
}
func (f *fakeItems) Assignments(context.Context, []int) ([]Item, error) { return f.assigns, nil }
func (f *fakeItems) Quizzes(context.Context, []int) ([]Item, error)     { return f.quizzes, nil }
func (f *fakeItems) AssignSubmitted(_ context.Context, id, _ int) (bool, error) {
	return f.submitted[id], nil
}
func (f *fakeItems) QuizAttempted(_ context.Context, id, _ int) (bool, error) {
	return f.attempted[id], nil
}

type failingNotifier struct{}

func (failingNotifier) Send(context.Context, Message) error { return errors.New("送信失敗") }

func testNow() time.Time {
	loc, _ := time.LoadLocation("Asia/Tokyo")
	return time.Date(2026, 11, 13, 10, 0, 0, 0, loc)
}

func assign(id, cmid, course int, name, intro string, due int64) Item {
	return Item{Kind: "assign", ID: id, CMID: cmid, CourseID: course, Name: name, Intro: intro, Due: due, Modified: testNow().Unix()}
}

func quiz(id, cmid, course int, name, intro string, closeAt int64) Item {
	return Item{Kind: "quiz", ID: id, CMID: cmid, CourseID: course, Name: name, Intro: intro, Due: closeAt, Modified: testNow().Unix()}
}

func newItemsApp(t *testing.T, fi *fakeItems) (*App, *recorder, *time.Time) {
	t.Helper()
	now := testNow()
	app, rec := newTestApp(t, &fakeSource{}, &now, "")
	app.items = fi
	return app, rec, &now
}

func TestScanFirstRunIsSilentThenDetectsNew(t *testing.T) {
	fi := &fakeItems{
		courses: []Course{{ID: 10, FullName: "システムプログラミング"}},
		assigns: []Item{assign(1, 101, 10, "第1回", "", 0)},
		quizzes: []Item{quiz(1, 201, 10, "小テスト1", "", 0)}, // 課題と小テストで ID が同じでも別物
	}
	app, rec, now := newItemsApp(t, fi)
	ctx := context.Background()

	if err := app.scanItems(ctx, *now); err != nil {
		t.Fatal(err)
	}
	if len(rec.msgs) != 0 {
		t.Fatalf("初回は記録だけのはずが %d 件通知した", len(rec.msgs))
	}
	if err := app.scanItems(ctx, *now); err != nil || len(rec.msgs) != 0 {
		t.Fatalf("変化が無ければ通知しない: err=%v msgs=%d", err, len(rec.msgs))
	}

	fi.assigns = append(fi.assigns, assign(2, 102, 10, "第2回レポート", "", 0))
	fi.quizzes = append(fi.quizzes, quiz(2, 202, 10, "小テスト2", "", 0))
	if err := app.scanItems(ctx, *now); err != nil {
		t.Fatal(err)
	}
	if len(rec.msgs) != 2 {
		t.Fatalf("新しい 2 件だけ通知するはずが %d 件", len(rec.msgs))
	}
	titles := rec.msgs[0].Title + "|" + rec.msgs[1].Title
	if !strings.Contains(titles, "新しい課題: 第2回レポート") || !strings.Contains(titles, "新しい小テスト: 小テスト2") {
		t.Errorf("題名 = %q", titles)
	}
	if err := app.scanItems(ctx, *now); err != nil || len(rec.msgs) != 2 {
		t.Fatalf("同じものを二度通知しない: err=%v msgs=%d", err, len(rec.msgs))
	}
}

func TestScanNewCourseIsSilent(t *testing.T) {
	fi := &fakeItems{
		courses: []Course{{ID: 10, FullName: "A"}},
		assigns: []Item{assign(1, 101, 10, "A1", "", 0)},
	}
	app, rec, now := newItemsApp(t, fi)
	ctx := context.Background()
	if err := app.scanItems(ctx, *now); err != nil {
		t.Fatal(err)
	}

	// 学期の始めに新しいコースに登録された: 既存の課題が一度に通知されない
	fi.courses = append(fi.courses, Course{ID: 20, FullName: "B"})
	fi.assigns = append(fi.assigns, assign(2, 102, 20, "B1", "", 0), assign(3, 103, 20, "B2", "", 0))
	fi.quizzes = append(fi.quizzes, quiz(5, 205, 20, "Bテスト", "", 0))
	if err := app.scanItems(ctx, *now); err != nil {
		t.Fatal(err)
	}
	if len(rec.msgs) != 0 {
		t.Fatalf("初めて見るコースは通知しない: %d 件", len(rec.msgs))
	}

	// そのコースに後から追加された課題は通知する
	fi.assigns = append(fi.assigns, assign(4, 104, 20, "B3", "", 0))
	if err := app.scanItems(ctx, *now); err != nil {
		t.Fatal(err)
	}
	if len(rec.msgs) != 1 || !strings.Contains(rec.msgs[0].Title, "B3") {
		t.Fatalf("追加された課題だけ通知するはず: %+v", rec.msgs)
	}
}

func TestScanSendFailureIsRetried(t *testing.T) {
	fi := &fakeItems{courses: []Course{{ID: 10, FullName: "A"}}, assigns: []Item{assign(1, 101, 10, "A1", "", 0)}}
	app, _, now := newItemsApp(t, fi)
	ctx := context.Background()
	if err := app.scanItems(ctx, *now); err != nil {
		t.Fatal(err)
	}
	fi.assigns = append(fi.assigns, assign(2, 102, 10, "A2", "", 0))
	app.out = failingNotifier{}
	if err := app.scanItems(ctx, *now); err == nil {
		t.Fatal("送信失敗はエラーになるはず")
	}
	rec := &recorder{}
	app.out = rec
	if err := app.scanItems(ctx, *now); err != nil || len(rec.msgs) != 1 {
		t.Fatalf("送れなかったものは次の確認で送る: err=%v msgs=%d", err, len(rec.msgs))
	}
}

func TestScanInterval(t *testing.T) {
	fi := &fakeItems{courses: []Course{{ID: 10, FullName: "A"}}, assigns: []Item{assign(1, 101, 10, "A1", "", 0)}}
	app, rec, now := newItemsApp(t, fi)
	ctx := context.Background()
	app.maybeScanItems(ctx, *now) // 初回（記録のみ）
	fi.assigns = append(fi.assigns, assign(2, 102, 10, "A2", "", 0))
	app.maybeScanItems(ctx, now.Add(5*time.Minute))
	if len(rec.msgs) != 0 {
		t.Fatal("1 時間たつまでは確認しない")
	}
	app.maybeScanItems(ctx, now.Add(61*time.Minute))
	if len(rec.msgs) != 1 {
		t.Fatalf("1 時間たったら確認する: %d", len(rec.msgs))
	}
}

func TestNewItemMessageDeadlines(t *testing.T) {
	loc := tokyo(t)
	app, _, now := newItemsApp(t, &fakeItems{})

	// 課題: HOPE 上の締切が未設定 → 説明文から読み取って登録する
	it := assign(1, 101, 10, "第3回レポート", "<p>レポートは11月20日(金)17時までに提出すること</p>", 0)
	it.CourseName = "システムプログラミング"
	it.Open = time.Date(2026, 11, 18, 9, 0, 0, 0, loc).Unix()
	msg, inf := app.newItemMessage(it, *now, app.registerFunc())
	if inf == nil || inf.Due != time.Date(2026, 11, 20, 17, 0, 0, 0, loc).Unix() {
		t.Fatalf("登録する締切 = %+v", inf)
	}
	for _, want := range []string{"システムプログラミング", "未設定", "提出開始:** 11/18(水) 09:00", "11/20(金) 17:00", "締切通知の対象にしました", "根拠"} {
		if !strings.Contains(msg.Description, want) {
			t.Errorf("通知文に %q が無い:\n%s", want, msg.Description)
		}
	}
	if msg.URL != "https://hope.example/mod/assign/view.php?id=101" {
		t.Errorf("URL = %q", msg.URL)
	}

	// 小テスト: timeclose が設定されていれば、説明文は読まない
	q := quiz(2, 201, 10, "小テスト1", "12月3日までに受験してください", time.Date(2026, 11, 25, 23, 59, 0, 0, loc).Unix())
	msg, inf = app.newItemMessage(q, *now, app.registerFunc())
	if inf != nil {
		t.Errorf("HOPE 上の締切があるのに読み取った締切を登録した: %+v", inf)
	}
	if !strings.Contains(msg.Description, "HOPE上の締切:** 11/25(水) 23:59") || strings.Contains(msg.Description, "説明文から") {
		t.Errorf("通知文:\n%s", msg.Description)
	}

	// 小テスト: timeclose が 0 のときだけ説明文から読み取る
	q = quiz(3, 202, 10, "小テスト2", "12月3日17時までに受験してください", 0)
	msg, inf = app.newItemMessage(q, *now, app.registerFunc())
	if inf == nil || inf.Kind != "quiz" || inf.Due != time.Date(2026, 12, 3, 17, 0, 0, 0, loc).Unix() {
		t.Fatalf("小テストの登録する締切 = %+v", inf)
	}
	if !strings.Contains(msg.Description, "未設定") {
		t.Errorf("通知文:\n%s", msg.Description)
	}

	// 候補が複数 → 登録せず、候補を並べる
	it = assign(4, 103, 10, "課題", "12月3日までに下書き。12月10日までに提出。", 0)
	msg, inf = app.newItemMessage(it, *now, app.registerFunc())
	if inf != nil {
		t.Errorf("決められないのに登録した: %+v", inf)
	}
	for _, want := range []string{"決められませんでした", "候補1: 12/3(木) 23:59", "候補2: 12/10(木) 23:59"} {
		if !strings.Contains(msg.Description, want) {
			t.Errorf("通知文に %q が無い:\n%s", want, msg.Description)
		}
	}

	// 読み取れない
	it = assign(5, 104, 10, "自由課題", "自由に書いてください", 0)
	msg, inf = app.newItemMessage(it, *now, app.registerFunc())
	if inf != nil || !strings.Contains(msg.Description, "読み取れませんでした") {
		t.Errorf("読み取れない場合: inf=%+v\n%s", inf, msg.Description)
	}
}

func TestInferredDeadlineFlow(t *testing.T) {
	loc := tokyo(t)
	fi := &fakeItems{
		courses: []Course{{ID: 10, FullName: "システムプログラミング"}},
		assigns: []Item{assign(1, 101, 10, "既存", "", 0)},
	}
	app, _, now := newItemsApp(t, fi)
	ctx := context.Background()
	if err := app.scanItems(ctx, *now); err != nil {
		t.Fatal(err)
	}
	fi.assigns = append(fi.assigns, assign(2, 102, 10, "第3回レポート", "11月20日(金)17時までに提出", 0))
	if err := app.scanItems(ctx, *now); err != nil {
		t.Fatal(err)
	}
	if len(app.inferred.Snapshot()) != 1 {
		t.Fatalf("読み取った締切が登録されていない: %+v", app.inferred.Snapshot())
	}
	due := time.Date(2026, 11, 20, 17, 0, 0, 0, loc)

	// 既存の締切通知の対象になる
	events, err := app.pending(ctx, *now, now.Add(30*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || !events[0].Due().Equal(due) || events[0].CMID() != 102 {
		t.Fatalf("pending = %+v", events)
	}

	// 提出済みなら対象にしない
	fi.submitted = map[int]bool{2: true}
	if events, _ = app.pending(ctx, *now, now.Add(30*24*time.Hour)); len(events) != 0 {
		t.Fatalf("提出済みなのに対象になっている: %+v", events)
	}
	fi.submitted = nil

	// 後から HOPE 側で締切が設定されたら、読み取った締切は捨てる
	fi.assigns[1].Due = time.Date(2026, 11, 22, 23, 59, 0, 0, loc).Unix()
	if err := app.scanItems(ctx, *now); err != nil {
		t.Fatal(err)
	}
	if len(app.inferred.Snapshot()) != 0 {
		t.Fatalf("読み取った締切が残っている: %+v", app.inferred.Snapshot())
	}
	if events, _ = app.pending(ctx, *now, now.Add(30*24*time.Hour)); len(events) != 0 {
		t.Fatalf("捨てたはずが対象になっている: %+v", events)
	}
}

func TestInferredQuizAttempted(t *testing.T) {
	loc := tokyo(t)
	fi := &fakeItems{attempted: map[int]bool{7: true}}
	app, _, now := newItemsApp(t, fi)
	app.inferred = NewInferredStore("")
	app.inferred.Add(Inferred{Kind: "quiz", ID: 7, CMID: 207, CourseID: 10, Name: "小テスト", Due: time.Date(2026, 11, 20, 23, 59, 0, 0, loc).Unix()})
	events, err := app.pending(context.Background(), *now, now.Add(30*24*time.Hour))
	if err != nil || len(events) != 0 {
		t.Fatalf("受験済みなのに対象になっている: err=%v %+v", err, events)
	}
}

func TestNoDuplicateWithTimeline(t *testing.T) {
	loc := tokyo(t)
	due := time.Date(2026, 11, 14, 9, 30, 0, 0, loc) // 24 時間以内
	// タイムラインにも同じ課題（cmid 102）がある
	src := &fakeSource{events: []Event{ev(50, "第3回レポート", due, 102)}}
	now := testNow()
	app, rec := newTestApp(t, src, &now, "")
	app.items = &fakeItems{}
	app.inferred = NewInferredStore("")
	app.inferred.Add(Inferred{Kind: "assign", ID: 2, CMID: 102, CourseID: 10, Name: "第3回レポート", Due: due.Unix()})

	ctx := context.Background()
	for range 2 {
		if err := app.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if len(rec.msgs) != 1 {
		t.Fatalf("同じ課題の締切通知は 1 回だけのはず: %d 件 %+v", len(rec.msgs), rec.msgs)
	}
	if strings.Contains(rec.msgs[0].Title, "推定") {
		t.Errorf("タイムライン側が優先されるはず: %q", rec.msgs[0].Title)
	}
}

func TestInferredDeadlineReminderOnce(t *testing.T) {
	loc := tokyo(t)
	due := time.Date(2026, 11, 14, 9, 30, 0, 0, loc)
	now := testNow()
	app, rec := newTestApp(t, &fakeSource{}, &now, "")
	app.items = &fakeItems{}
	app.inferred = NewInferredStore("")
	app.inferred.Add(Inferred{Kind: "assign", ID: 2, CMID: 102, CourseID: 10, Name: "第3回レポート", Due: due.Unix()})

	ctx := context.Background()
	for range 3 {
		if err := app.Tick(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if len(rec.msgs) != 1 || !strings.Contains(rec.msgs[0].Title, "締切24時間前") {
		t.Fatalf("読み取った締切も 24 時間前に 1 回だけ通知するはず: %+v", rec.msgs)
	}
}

// 月日・締切の語・曜日がそろわない読み取りは、登録せず候補として表示するだけ。
func TestNewItemMessageOnlyStrictMatchesAreRegistered(t *testing.T) {
	app, _, now := newItemsApp(t, &fakeItems{})
	cases := []struct {
		name, intro string
		registered  bool
		want        string
	}{
		{"月日・締切の語・曜日がそろう", "11月20日(金)17時までに提出", true, "（番号: 1）"},
		{"曜日が合わない", "11月20日(木)17時までに提出", false, "曜日が合いません"},
		{"月が無い", "20日までに提出", false, "候補1: 11/20(金) 23:59"},
		{"相対表現", "明日17時までに提出", false, "候補1: 11/14(土) 17:00"},
		{"締切の語が近くに無い", "11月20日に授業があります", false, "候補1: 11/20(金) 23:59"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			app.inferred = NewInferredStore("")
			it := assign(1, 101, 10, "課題", c.intro, 0)
			msg, inf := app.newItemMessage(it, *now, app.registerFunc())
			if (inf != nil) != c.registered || (len(app.inferred.Snapshot()) == 1) != c.registered {
				t.Fatalf("登録 = %v, want %v\n%s", inf != nil, c.registered, msg.Description)
			}
			if !strings.Contains(msg.Description, c.want) {
				t.Errorf("通知文に %q が無い:\n%s", c.want, msg.Description)
			}
			if !c.registered && !strings.Contains(msg.Description, "登録していません") {
				t.Errorf("登録していない旨が無い:\n%s", msg.Description)
			}
		})
	}
}

// 取得（コース一覧）に失敗したら、1 時間待たずに短い間隔でやり直す。成功した時刻（LastScan）は進めない。
func TestScanFetchFailureRetriesSoonWithBackoff(t *testing.T) {
	fi := &fakeItems{courses: []Course{{ID: 10, FullName: "A"}}, assigns: []Item{assign(1, 101, 10, "A1", "", 0)}}
	app, rec, now := newItemsApp(t, fi)
	ctx := context.Background()
	app.maybeScanItems(ctx, *now) // 初回（記録のみ）
	okAt := app.state.LastScan
	if okAt == 0 {
		t.Fatal("成功したら LastScan が進むはず")
	}

	fi.assigns = append(fi.assigns, assign(2, 102, 10, "A2", "", 0))
	fi.coursesErr = errors.New("HOPE に接続できません")
	t1 := now.Add(61 * time.Minute)
	app.maybeScanItems(ctx, t1) // 失敗
	if app.state.LastScan != okAt {
		t.Fatalf("失敗では LastScan を進めない: %d → %d", okAt, app.state.LastScan)
	}
	calls := fi.calls

	app.maybeScanItems(ctx, t1.Add(4*time.Minute))
	if fi.calls != calls {
		t.Fatal("失敗の直後（5 分未満）は、まだ確認しない")
	}
	app.maybeScanItems(ctx, t1.Add(6*time.Minute)) // 2 回目の失敗
	if fi.calls != calls+1 {
		t.Fatalf("5 分たったら確認し直す: calls=%d want %d", fi.calls, calls+1)
	}
	calls = fi.calls
	app.maybeScanItems(ctx, t1.Add(6*time.Minute).Add(9*time.Minute))
	if fi.calls != calls {
		t.Fatal("2 回続けて失敗したら、間隔を広げる（10 分未満では確認しない）")
	}

	fi.coursesErr = nil
	app.maybeScanItems(ctx, t1.Add(6*time.Minute).Add(11*time.Minute)) // 回復
	if len(rec.msgs) != 1 {
		t.Fatalf("回復したら新しい課題を通知する: %d", len(rec.msgs))
	}
	if app.state.LastScan == okAt {
		t.Fatal("成功したら LastScan が進むはず")
	}
	calls = fi.calls
	app.maybeScanItems(ctx, t1.Add(6*time.Minute).Add(11*time.Minute).Add(10*time.Minute))
	if fi.calls != calls {
		t.Fatal("成功した後は、通常の間隔（1 時間）に戻る")
	}
}

// 何度失敗しても、やり直しの間隔は 1 時間（通常の間隔）を超えない。
func TestScanBackoffIsCappedAtInterval(t *testing.T) {
	fi := &fakeItems{courses: []Course{{ID: 10, FullName: "A"}}, coursesErr: errors.New("接続できません")}
	app, _, now := newItemsApp(t, fi)
	ctx := context.Background()
	at := *now
	for i := 0; i < 12; i++ {
		app.maybeScanItems(ctx, at)
		at = at.Add(itemScanInterval) // 常に 1 時間後
	}
	calls := fi.calls
	app.maybeScanItems(ctx, at)
	if fi.calls != calls+1 {
		t.Fatal("多数回失敗した後でも、1 時間たてば必ず確認する")
	}
}

// 古い形式の state.json（last_scan だけがあり、失敗回数などの項目がない）でも動く。
func TestScanOldStateFormat(t *testing.T) {
	var st State
	if err := json.Unmarshal([]byte(`{"sent":{},"last_scan":1000,"known_courses":{"10":true},"known_items":{"assign:1":true}}`), &st); err != nil {
		t.Fatal(err)
	}
	fi := &fakeItems{courses: []Course{{ID: 10, FullName: "A"}}, assigns: []Item{assign(1, 101, 10, "A1", "", 0)}}
	app, rec, now := newItemsApp(t, fi)
	app.state = &st
	app.maybeScanItems(context.Background(), *now) // last_scan は大昔なので確認する
	if fi.calls != 1 || len(rec.msgs) != 0 {
		t.Fatalf("古い形式でも確認でき、既知の課題は通知しない: calls=%d msgs=%d", fi.calls, len(rec.msgs))
	}
}

type failTitleNotifier struct {
	failName string
	failed   bool
	rec      *recorder
}

func (n *failTitleNotifier) Send(ctx context.Context, m Message) error {
	if !n.failed && strings.Contains(m.Title, n.failName) {
		n.failed = true
		return errors.New("送信失敗")
	}
	return n.rec.Send(ctx, m)
}

// 2 件のうち 1 件目の送信に失敗しても、2 件目は送る。失敗した 1 件目は次の確認で 1 回だけ送り、送れたものは重複して送らない。
func TestScanPartialSendFailureRetriesOnlyFailed(t *testing.T) {
	fi := &fakeItems{courses: []Course{{ID: 10, FullName: "A"}}, assigns: []Item{assign(1, 101, 10, "A1", "", 0)}}
	app, _, now := newItemsApp(t, fi)
	ctx := context.Background()
	if err := app.scanItems(ctx, *now); err != nil {
		t.Fatal(err)
	}
	a2, a3 := assign(2, 102, 10, "A2", "", 0), assign(3, 103, 10, "A3", "", 0)
	a2.Modified, a3.Modified = now.Unix()+1, now.Unix()+2
	fi.assigns = append(fi.assigns, a2, a3)

	rec := &recorder{}
	app.out = &failTitleNotifier{failName: "A2", rec: rec}
	if err := app.scanItems(ctx, *now); err == nil {
		t.Fatal("送信に失敗した分があるので、エラーを返すはず")
	}
	if len(rec.msgs) != 1 || !strings.Contains(rec.msgs[0].Title, "A3") {
		t.Fatalf("失敗した A2 の後ろの A3 は送る: %+v", rec.msgs)
	}
	if err := app.scanItems(ctx, *now); err != nil {
		t.Fatal(err)
	}
	if len(rec.msgs) != 2 || !strings.Contains(rec.msgs[1].Title, "A2") {
		t.Fatalf("A2 だけをやり直し、A3 は重複して送らない: %+v", rec.msgs)
	}
}

type tokenExpiredNotifier struct{ calls int }

func (n *tokenExpiredNotifier) Send(context.Context, Message) error {
	n.calls++
	return ErrInvalidToken
}

// トークン切れのときは、残りを試さずにすぐ返す。
func TestScanInvalidTokenStopsSending(t *testing.T) {
	fi := &fakeItems{courses: []Course{{ID: 10, FullName: "A"}}, assigns: []Item{assign(1, 101, 10, "A1", "", 0)}}
	app, _, now := newItemsApp(t, fi)
	ctx := context.Background()
	if err := app.scanItems(ctx, *now); err != nil {
		t.Fatal(err)
	}
	fi.assigns = append(fi.assigns, assign(2, 102, 10, "A2", "", 0), assign(3, 103, 10, "A3", "", 0))
	n := &tokenExpiredNotifier{}
	app.out = n
	if err := app.scanItems(ctx, *now); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("ErrInvalidToken を返すはず: %v", err)
	}
	if n.calls != 1 {
		t.Fatalf("トークン切れでは 1 件目で止める: calls=%d", n.calls)
	}
}

// 送れた分は state.json に保存され、読み直しても再送されない。失敗した分は残る。
func TestScanSavesSentItemsToStateFile(t *testing.T) {
	fi := &fakeItems{courses: []Course{{ID: 10, FullName: "A"}}, assigns: []Item{assign(1, 101, 10, "A1", "", 0)}}
	app, _, now := newItemsApp(t, fi)
	app.cfg.StateFile = filepath.Join(t.TempDir(), "state.json")
	ctx := context.Background()
	if err := app.scanItems(ctx, *now); err != nil {
		t.Fatal(err)
	}
	a2, a3 := assign(2, 102, 10, "A2", "", 0), assign(3, 103, 10, "A3", "", 0)
	a2.Modified, a3.Modified = now.Unix()+1, now.Unix()+2
	fi.assigns = append(fi.assigns, a2, a3)
	app.out = &failTitleNotifier{failName: "A2", rec: &recorder{}}
	_ = app.scanItems(ctx, *now)

	st, err := loadState(app.cfg.StateFile)
	if err != nil {
		t.Fatal(err)
	}
	if !st.KnownItems["assign:3"] || st.KnownItems["assign:2"] {
		t.Fatalf("送れた A3 だけが保存されているはず: %+v", st.KnownItems)
	}
}
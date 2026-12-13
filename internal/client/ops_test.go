package client

import (
	"encoding/json"
	"fmt"
	"testing"
)

func applyTestOps(d *wireDocument, ops string) (wireUpdate, error) {
	frame, err := parseWireFrame([]byte(`{"ops":` + ops + `}`))
	if err != nil {
		return wireUpdate{}, err
	}
	return d.apply(frame.ops)
}

func requireOps(t *testing.T, d *wireDocument, ops string) wireUpdate {
	t.Helper()
	u, err := applyTestOps(d, ops)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func requireDocument(t *testing.T, u wireUpdate, want string) {
	t.Helper()
	var got json.RawMessage
	if ok, err := u.decode(&got); !ok || err != nil || string(got) != want {
		t.Fatalf("document = %s, present %v, err %v; want %s", got, ok, err, want)
	}
}

func TestChordOrderedOps(t *testing.T) {
	var d wireDocument
	requireOps(t, &d, `[["r",{"gone":0}]]`)
	u := requireOps(t, &d, `[
		["r",{"xs":[1,2,3],"t":"check✔","key":true}],
		["s",["xs",3],4], ["s",["xs",0],0], ["s",["obj"],{"n":9007199254740993}],
		["d",["key"]], ["d",["absent"]], ["d",["xs",1]],
		["a",["t"],"🙂ok"], ["t",["t"],8],
		["p",["xs"],1,1,["a","b"]], ["m",["xs"],[3,0,2,1]]
	]`)
	requireDocument(t, u, `{"obj":{"n":9007199254740993},"t":"ok","xs":[4,0,"b","a"]}`)

	u = requireOps(t, &d, `[["r",[1,2]],["p",[],0,1,[]],["p",[],1,0,[3,4]],["m",[],[2,0,1]]]`)
	requireDocument(t, u, `[4,2,3]`)
	u = requireOps(t, &d, `[["p",[],1,18446744073709551615,[]],["d",[0]],["m",[],[]]]`)
	requireDocument(t, u, `[]`)
}

func TestChordTrimUTF16(t *testing.T) {
	for _, tc := range []struct {
		units string
		want  string
	}{
		{"0", "✔🙂ok"},
		{"1", "🙂ok"},
		{"3", "ok"},
		{"4", "k"},
		{"20", ""},
		{"18446744073709551615", ""},
	} {
		t.Run(tc.units, func(t *testing.T) {
			var d wireDocument
			u := requireOps(t, &d, fmt.Sprintf(`[["r",{"t":"✔🙂ok"}],["t",["t"],%s]]`, tc.units))
			var got string
			if ok, err := u.decode(&got, "t"); !ok || err != nil || got != tc.want {
				t.Fatalf("trimmed = %q, present %v, err %v; want %q", got, ok, err, tc.want)
			}
		})
	}
}

func TestChordTrimRejectsCutInsideFormedPair(t *testing.T) {
	var d wireDocument
	requireOps(t, &d, `[["r",{"t":"✔🙂ok","other":0}]]`)
	if _, err := applyTestOps(&d, `[["s",["other"],1],["t",["t"],2]]`); err == nil {
		t.Error("accepted trim inside a complete surrogate pair")
	}
	requireDocument(t, requireOps(t, &d, `[]`), `{"other":0,"t":"✔🙂ok"}`)
	requireOps(t, &d, `[["s",["t"],"✔"],["a",["t"],"\ud83d"]]`)
	requireOps(t, &d, `[["a",["t"],"\ude42ok"]]`)
	if _, err := applyTestOps(&d, `[["t",["t"],2]]`); err == nil {
		t.Fatal("accepted trim inside a pair formed by appends")
	}
	requireDocument(t, requireOps(t, &d, `[["t",["t"],3]]`), `{"other":0,"t":"ok"}`)
}

func TestChordTrimWithLoneSurrogates(t *testing.T) {
	for _, tc := range []struct {
		name, start, trim, suffix, want string
	}{
		{"keep high for join", `✔\ud83d`, "1", `\ude42!`, `🙂!`},
		{"drop high before low arrives", `✔\ud83d`, "2", `\ude42!`, `�!`},
		{"drop leading low", `\ude42\ud83d`, "1", `\ude42!`, `🙂!`},
		{"drop full pair before lone high", `\uD83d\uDe42\uD83D`, "2", `\uDE42!`, `🙂!`},
		{"keep interior halves distinct", `\ude42x\ud83d`, "0", `\ude42!`, `�x🙂!`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var d wireDocument
			// A snapshot or a splice can introduce a partial string, not just a.
			requireOps(t, &d, `[["r",[]],["p",[],0,0,["`+tc.start+`"]]]`)
			requireOps(t, &d, `[["t",[0],`+tc.trim+`]]`)
			u := requireOps(t, &d, `[["a",[0],"`+tc.suffix+`"]]`)
			var got string
			if ok, err := u.decode(&got, 0); !ok || err != nil || got != tc.want {
				t.Fatalf("trim and append = %q, present %v, err %v; want %q", got, ok, err, tc.want)
			}
		})
	}
}

func TestChordRejectsInvalidOpsAtomically(t *testing.T) {
	cases := map[string]string{
		"not tuple": `"s"`, "empty": `[]`, "non-string verb": `[1]`,
		"unknown": `["x",["t"],1]`, "r short": `["r"]`, "r long": `["r",{},{}]`,
		"s short": `["s",["t"]]`, "d long": `["d",["t"],null]`,
		"a short": `["a","text"]`, "t long": `["t",["t"],1,2]`,
		"p short": `["p",0,0,[]]`, "m short": `["m",[]]`,
		"not path": `["s","t",0]`, "null path": `["p",null,0,0,[]]`,
		"boolean segment": `["s",[false],0]`, "null segment": `["s",[null],0]`,
		"array segment": `["s",[[]],0]`, "object segment": `["s",[{}],0]`,
		"negative segment": `["s",["xs",-1],0]`, "fraction segment": `["s",["xs",0.5],0]`,
		"index overflow": `["s",["xs",18446744073709551616],0]`,
		"s sparse":       `["s",["xs",3],0]`, "d past end": `["d",["xs",2]]`,
		"missing parent": `["s",["other","b"],0]`,
		"scalar parent":  `["s",["t","b"],0]`, "null parent": `["s",["nil","b"],0]`,
		"array string index": `["s",["xs","0"],0]`, "object numeric index": `["s",["obj",0],0]`,
		"s root": `["s",[],0]`, "d root": `["d",[]]`, "a root": `["a",[],"x"]`, "t root": `["t",[],1]`,
		"a missing": `["a",["other"],"x"]`, "a bad target": `["a",["xs",0],"x"]`, "a bad argument": `["a",["t"],null]`,
		"t bad target": `["t",["xs"],1]`, "t negative": `["t",["t"],-1]`,
		"t fraction": `["t",["t"],0.25]`, "t string": `["t",["t"],"1"]`, "t overflow": `["t",["t"],18446744073709551616]`,
		"p bad target": `["p",["obj"],0,0,[]]`, "p missing": `["p",["other"],0,0,[]]`,
		"p negative index": `["p",["xs"],-1,0,[]]`, "p past end": `["p",["xs"],3,0,[]]`,
		"p negative remove": `["p",["xs"],0,-1,[]]`, "p fraction remove": `["p",["xs"],0,1.2,[]]`,
		"p overflow remove": `["p",["xs"],0,18446744073709551616,[]]`,
		"p bad items":       `["p",["xs"],0,0,null]`,
		"m bad target":      `["m",["t"],[]]`, "m non-array order": `["m",["xs"],null]`,
		"m duplicate": `["m",["xs"],[0,0]]`, "m short order": `["m",["xs"],[0]]`,
		"m long order":   `["m",["xs"],[0,1,2]]`,
		"m out of range": `["m",["xs"],[0,2]]`, "m string": `["m",["xs"],[0,"1"]]`,
		"m negative": `["m",["xs"],[0,-1]]`, "m fraction": `["m",["xs"],[0,1.1]]`,
	}
	for _, seg := range []string{"__proto__", "constructor", "prototype"} {
		cases["reserved last "+seg] = fmt.Sprintf(`["s",["obj",%q],0]`, seg)
		cases["reserved middle "+seg] = fmt.Sprintf(`["d",["obj",%q,"b"]]`, seg)
		cases["reserved splice "+seg] = fmt.Sprintf(`["p",["obj",%q],0,0,[]]`, seg)
	}
	const initial = `{"nil":null,"obj":{"x":1},"t":"ok","xs":[1,2]}`
	for name, op := range cases {
		t.Run(name, func(t *testing.T) {
			var d wireDocument
			requireOps(t, &d, `[["r",`+initial+`]]`)
			if _, err := applyTestOps(&d, `[["s",["obj","x"],9],["d",["xs",0]],["s",["xs",1],2],`+op+`]`); err == nil {
				t.Fatal("accepted invalid op", op)
			}
			requireDocument(t, requireOps(t, &d, `[]`), initial)
		})
	}
	var d wireDocument
	requireOps(t, &d, `[["r",`+initial+`]]`)
	if _, err := applyTestOps(&d, `[["r",{"new":true}],["d",[]]]`); err == nil {
		t.Fatal("accepted invalid batch containing a replacement")
	}
	requireDocument(t, requireOps(t, &d, `[]`), initial)
}

func TestChordSelectivelyDecodesChangedParts(t *testing.T) {
	var d wireDocument
	u := requireOps(t, &d, `[["r",{"entries":[1],"docs":{"pi.live":{"tools":[{"output":"a"},{"output":"b"}],"state":"running"}}}]]`)
	if !u.affects("entries") || !u.affects("docs", "pi.live", "tools", 0, "output") || !u.affects("name") {
		t.Fatal("whole replacement must invalidate all projections")
	}
	u = requireOps(t, &d, `[["a",["docs","pi.live","tools",1,"output"],"✔"]]`)
	if !u.affects("docs", "pi.live") || !u.affects("docs", "pi.live", "tools", 1, "output") ||
		u.affects("entries") || u.affects("docs", "pi.live", "state") || u.affects("docs", "pi.live", "tools", 0) {
		t.Fatal("tool output did not stay local to the changed path")
	}
	var output string
	if ok, err := u.decode(&output, "docs", "pi.live", "tools", 1, "output"); !ok || err != nil || output != "b✔" {
		t.Fatalf("output = %q, present %v, err %v", output, ok, err)
	}
	u = requireOps(t, &d, `[["d",["docs","pi.live","tools",0]],["d",["docs","pi.live","state"]]]`)
	if !u.affects("docs", "pi.live", "tools", 1) || !u.affects("docs", "pi.live", "state") || u.affects("entries") {
		t.Fatal("a deletion must invalidate shifted indexes or the absent key")
	}
	if ok, err := u.decode(&output, "docs", "pi.live", "tools", 1); ok || err != nil {
		t.Fatalf("removed slot reported present %v, err %v", ok, err)
	}
}

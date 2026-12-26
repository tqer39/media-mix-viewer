// Package mover puts books of the read-only library into a trash folder and back,
// for the viewer, which cannot write there itself. It runs as a process of its own
// and only on Linux.
//
// No book is ever deleted here, and no command to do so exists. A book is touched
// by moveBook alone, which renames without replacing anything and never copies.
// Everything that can remove or overwrite a file is in change_linux.go, and takes
// names of the mover's own files only; TestOnlyOwnFilesAreRemoved keeps it so.
package mover

import (
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const (
	trashFolder  = ".mmv-trash"
	markerFile   = "marker"
	lockFile     = "lock"
	stateFile    = "state.json"
	finishedFile = "finished.jsonl"
	ownerFile    = "owner.json"
	bookSuffix   = ".trashed"
	recordSuffix = ".json"
	tempSuffix   = ".tmp"
	probeFile    = "probe"      // in the trash
	probeOutside = ".mmv-probe" // at the top of the library
	folderPrefix = ".mmv-new-"  // a folder that is not ready for its name

	// DefaultSocket is where the viewer and the health check find the mover.
	DefaultSocket = "/run/mover/mover.sock"
)

var (
	// ErrBusy means that another mover, or one of its commands, uses the trash.
	ErrBusy = errors.New("移動係が動いています。何も変えずに終わります")
	// ErrLeft means that return-all could not put every book back.
	ErrLeft = errors.New("戻せなかった本があります。ファイルはゴミ箱に残っています")
)

// Config comes from the administrator when the mover starts. No command changes it.
type Config struct {
	Library    string
	Socket     string
	ViewerUID  uint32
	Marker     number
	DayLimit   int
	TotalLimit int
	// PurgeAsked: this version has no code for it, and says so.
	PurgeAsked bool
}

// Load reads the settings that every command needs. Only init has no marker yet.
func Load(lookup func(string) (string, bool), needMarker bool) (Config, error) {
	get := func(name, def string) string {
		if v, ok := lookup(name); ok && v != "" {
			return v
		}
		return def
	}
	c := Config{Library: get("MMV_MOVER_LIBRARY", "/library"), Socket: get("MMV_MOVER_SOCKET", DefaultSocket)}
	uid, err := strconv.ParseUint(get("MMV_MOVER_ALLOW_UID", ""), 10, 32)
	if err != nil || uid == 0 {
		return c, errors.New("MMV_MOVER_ALLOW_UID must be the user ID of the viewer, not root")
	}
	c.ViewerUID = uint32(uid)
	if needMarker {
		if c.Marker, err = parseNumber(get("MMV_MOVER_MARKER", "")); err != nil {
			return c, errors.New("MMV_MOVER_MARKER must be the number that mover init printed")
		}
	}
	for _, l := range []struct {
		name string
		to   *int
		def  int
	}{{"MMV_MOVER_DAY_LIMIT", &c.DayLimit, 300}, {"MMV_MOVER_TOTAL_LIMIT", &c.TotalLimit, 1000}} {
		*l.to, err = strconv.Atoi(get(l.name, strconv.Itoa(l.def)))
		if err != nil || *l.to < 1 || *l.to > 100000 {
			return c, fmt.Errorf("%s must be an integer between 1 and 100000", l.name)
		}
	}
	switch strings.ToLower(get("MMV_MOVER_PURGE", "false")) {
	case "false":
	case "true":
		c.PurgeAsked = true
	default:
		return c, errors.New("MMV_MOVER_PURGE must be true or false")
	}
	return c, nil
}

// number names one move of one book, or the trash itself (the marker): 32 lower
// case hexadecimal digits, so that it is safe as part of a file name.
type number string

func parseNumber(s string) (number, error) {
	if raw, err := hex.DecodeString(s); err != nil || len(raw) != 16 || strings.ToLower(s) != s {
		return "", errors.New("not a number of 32 hexadecimal digits")
	}
	return number(s), nil
}

func (n *number) UnmarshalText(raw []byte) (err error) {
	*n, err = parseNumber(string(raw))
	return err
}

func (n number) book() string { return string(n) + bookSuffix }

// reason says why something was refused or needs a person. The text is for the
// administrator's commands; viewers of the API go by the code.
type reason string

const (
	reasonPath       reason = "path"
	reasonLimitDay   reason = "limit_day"
	reasonLimitTotal reason = "limit_total"
	reasonChanged    reason = "changed"
	reasonNotFile    reason = "not_a_file"
	reasonLinked     reason = "linked"
	reasonNotFound   reason = "not_found"
	reasonUnwritable reason = "folder_not_writable"
	reasonReadOnly   reason = "read_only"
	reasonNoSpace    reason = "no_space"
	reasonOtherDisk  reason = "other_disk"
	reasonOccupied   reason = "place_occupied"
	reasonNoFolder   reason = "folder_not_made"
	reasonIO         reason = "io_error"
	reasonNumber     reason = "number_used"
	reasonUnknown    reason = "unknown_number"

	// About the database that may use the trash: see owner.go.
	reasonOwnerUnset   reason = "owner_unset"
	reasonOwnerBroken  reason = "owner_broken"
	reasonOwnerNewer   reason = "owner_newer"
	reasonOwnerUnsure  reason = "owner_unsure"
	reasonOwnerOther   reason = "owner_other"
	reasonOwnerChanged reason = "owner_changed"
	reasonOwnerActive  reason = "owner_active"

	// These need a person: see decide.
	checkDifferent reason = "check_different_file"
	checkBoth      reason = "check_in_both_places"
	checkMissing   reason = "check_missing"
	checkUnclear   reason = "check_cannot_look"
	checkRecord    reason = "check_record_unreadable"
	checkStray     reason = "check_book_without_open_record"
)

var reasonTexts = map[reason]string{
	reasonPath:         "この場所の本は扱えません",
	reasonLimitDay:     "24時間に移せる冊数に達しています",
	reasonLimitTotal:   "ゴミ箱がいっぱいです",
	reasonChanged:      "ファイルが変わっています",
	reasonNotFile:      "普通のファイルではありません",
	reasonLinked:       "ファイルに別の名前(ハードリンク)があります",
	reasonNotFound:     "ファイルがありません",
	reasonUnwritable:   "このフォルダーの本は移せません",
	reasonReadOnly:     "漫画の置き場に書き込めません",
	reasonNoSpace:      "空き容量が足りません",
	reasonOtherDisk:    "ゴミ箱と別のディスクにあります",
	reasonOccupied:     "同じ場所に別の本があります",
	reasonNoFolder:     "元のフォルダーを作れません",
	reasonIO:           "読み書きに失敗しました",
	reasonNumber:       "この番号は別の本に使われています",
	reasonUnknown:      "この番号の控えがありません",
	reasonOwnerUnset:   "このゴミ箱を使う DB が、まだ決まっていません",
	reasonOwnerBroken:  "このゴミ箱を使う DB の記録が壊れています",
	reasonOwnerNewer:   "このゴミ箱を使う DB の記録は、新しい版が書いたものです",
	reasonOwnerUnsure:  "この DB が、ゴミ箱を使う DB かどうかを見分けられません",
	reasonOwnerOther:   "このゴミ箱は、別の DB が使っています",
	reasonOwnerChanged: "このゴミ箱を使う DB の記録が、見た後に変わりました",
	reasonOwnerActive:  "このゴミ箱を使っている別の DB から、少し前に連絡がありました。または、まだ確かめています",
	checkDifferent:     "要確認: ゴミ箱のファイルが控えと違います",
	checkBoth:          "要確認: ゴミ箱と元の場所の両方にあります",
	checkMissing:       "要確認: ゴミ箱にも元の場所にもありません",
	checkUnclear:       "要確認: ファイルを確かめられません",
	checkRecord:        "要確認: 控えを読めません",
	checkStray:         "要確認: ゴミ箱に本がありますが、控えがないか、もう終わっています",
}

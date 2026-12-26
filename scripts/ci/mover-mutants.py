"""Break the mover on purpose, and what the viewer makes of its answers, one way at a time, and check that its lab notices.

Works on a copy of the server's source. Usage: mover-mutants.py OUT_DIR, as a user who
may use sudo. Other users must be able to enter OUT_DIR.
"""

import os
import pathlib
import shutil
import subprocess
import sys
from concurrent.futures import ThreadPoolExecutor

ROOT = pathlib.Path(__file__).resolve().parents[2]
CHANGE, LOOK, MOVER, SERVE = "change_linux.go", "look_linux.go", "mover_linux.go", "serve_linux.go"
OWNER, CLOCK = "owner.go", "clock.go"
CATALOGUE = "../library/trash.go"  # the side of the viewer

# name, test that must fail, (file, text, replacement)...
MUTANTS = [
    ("renames may replace a file", "TestL1Rename/ext4", (CHANGE, "newName, unix.RENAME_NOREPLACE)", "newName, 0)")),
    ("other mounts are entered", "TestL2MountInside/ext4", (LOOK, " | unix.RESOLVE_NO_XDEV", "")),
    ("links are followed", "TestL7Outside/ext4", (LOOK, "unix.RESOLVE_NO_SYMLINKS | ", "")),
    ("hard links are taken", "TestL7Outside/ext4", (LOOK, "case st.Nlink != 1:", "case st.Nlink == 0:")),
    ("the file is not compared after the move", "TestL8Swap/ext4", (MOVER, "q.identity) != seenSame {", "q.identity) == seenAbsent {")),
    ("every file system will do", "TestL10FileSystem/tmpfs", (LOOK, "case unix.EXT4_SUPER_MAGIC,", "case unix.TMPFS_MAGIC, unix.EXT4_SUPER_MAGIC,")),
    ("unfinished folders stay", "TestL11Kill/ext4", (MOVER, "if e.State == stateRestoring {", "if false {")),
    (
        "no line is written before a record goes",
        "TestL11KillWhilePacking/ext4",
        (MOVER, "			count++\n", "			if len(old) > 1000 {\n				count++\n			}\n"),
    ),
    (
        "nothing is synced",
        "TestL12PowerCut/ext4",
        (CHANGE, "err = f.Sync()", "err = nil"),
        (CHANGE, "	return trash.Sync()\n", "	return nil\n"),
        (CHANGE, "err := first.Sync()\n", "err := error(nil)\n"),
        (CHANGE, "errors.Join(err, second.Sync())", "err"),
    ),
    ("the content of the mover's files is not synced", "TestL12PowerCutWhilePacking/xfs", (CHANGE, "err = f.Sync()", "err = nil")),
    ("a refused move is not settled", "TestL20FolderNotWritable/ext4", (MOVER, "	if err := m.reconcile(e); err != nil {\n		m.log.Warn(\"record not brought in line, trying again later\", \"number\", e.Number, \"err\", err)\n	}\n	if e.check", "	if e.check")),
    ("the group is not passed on", "TestL21MissingFolder/ext4", (CHANGE, "unix.Fchown(fd(dir), -1, int(want.Gid))", "unix.Fchown(fd(dir), -1, -1)"), (CHANGE, "got.Gid != want.Gid || ", "")),
    ("a lost setgid is not noticed", "TestL21MissingFolder/ext4", (CHANGE, "got.Mode&0o7777 != want.Mode&0o7777", "got.Mode&0o777 != want.Mode&0o777")),
    (
        "the mode is not passed on",
        "TestL21ViewerReads/ext4",
        (CHANGE, "unix.Fchmod(fd(dir), want.Mode&0o7777)", "unix.Fchmod(fd(dir), 0o700)"),
        (CHANGE, " || got.Mode&0o7777 != want.Mode&0o7777", ""),
    ),
    ("a missing journal will do", "TestL10FileSystem/ext4 without a journal", (LOOK, '== "<none>"', '== "none"')),
    ("return-all needs a journal", "TestL10ReturnAllWithoutJournal/ext4", (MOVER, "if leaving && errors.Is(err, errNoJournal) {", "if false {")),
    ("the mover starts without a journal", "TestL10ReturnAllWithoutJournal/ext4", (MOVER, "if leaving && errors.Is(err, errNoJournal) {", "if errors.Is(err, errNoJournal) {")),
    ("nobody hears that the journal is missing", "TestL10ReturnAllWithoutJournal/ext3", (MOVER, "	if m.noJournal {\n", "	if false {\n")),
    ("ext2 will do if /sys is hidden", "TestL10HiddenSys/ext2", (LOOK, 'mountKind(string(mounts), dev) == "ext2"', 'mountKind(string(mounts), dev) == "ext3"')),
    ("another owner has to wait two seconds only", "TestOwnA6Quiet", (CLOCK, "var ownerQuiet = 2 * time.Minute", "var ownerQuiet = 2 * time.Second")),
    ("a name of its own comes from an alias of a struct", "TestOnlyOwnFilesAreRemoved", (MOVER, "	m.saveState()\n	for", "	type plain = struct{ name string }\n	var own ownName = plain{m.cfg.Marker.book()}\n	_ = removeOwn(m.trash, own)\n	for")),
    ("Btrfs will do", "TestL10FileSystem/btrfs", (LOOK, "case unix.EXT4_SUPER_MAGIC,", "case unix.BTRFS_SUPER_MAGIC, unix.EXT4_SUPER_MAGIC,")),
    ("a file is put back and the rest forgotten", "TestL8SwapAndKill/ext4", (MOVER, "return m.putBack(e, parent, name)", "return m.failed(e, reasonChanged, nil)")),
    ("return-all trusts the records", "TestLabReturnAllRecounts", (MOVER, "ok := strings.CutSuffix(name, bookSuffix); ok && !left[n]", "ok := strings.CutSuffix(name, bookSuffix); ok && n == \"\"")),
    ("a start trusts the records", "TestLabReturnAllRecounts", (MOVER, "(e == nil || e.State.final())", "e == nil")),
    ("an older finished.jsonl will do", "TestLabOlderFinishedFile", (MOVER, "len(lines) < saved.Finished", "len(lines) < 0")),
    ("a mended record is not read again", "TestLabMendedRecord", (SERVE, "if err := m.load(true); err != nil {", "if err := error(nil); err != nil {")),
    ("others wait while an answer is written", "TestLabAnswersNotRead", (SERVE, "	reply(w, code, a)\n", "	m.op.Lock()\n	defer m.op.Unlock()\n	reply(w, code, a)\n")),
    ("an answer may take for ever", "TestLabAnswersNotRead", (SERVE, "WriteTimeout: writeLimit, ", "")),
    ("init loses the number", "TestLabInitNotConfirmed", (MOVER, "	if !made {", "	if !made || err != nil {")),
    (
        "a book moves without a record",
        "TestL22FullOrReadOnly/ext4",
        (MOVER, "if err := m.save(e, stateMoving); err != nil {", "if err := m.save(e, stateMoving); err != nil && errors.Is(err, unix.EIO) {"),
    ),
    ("root may connect", "TestLabPeers", (SERVE, "(who.Uid == p.m.cfg.ViewerUID ||", "(who.Uid == 0 || who.Uid == p.m.cfg.ViewerUID ||")),
    ("the mover's user may do everything", "TestLabPeers", (SERVE, 'if r.Method != http.MethodGet || r.URL.Path != "/v1/status" {', "if false {")),
    ("two may hold the trash", "TestLabReturnAll", (LOOK, "err = ErrBusy", "err = nil")),
    ("a book is unlinked", "TestLabNoCallRemovesABook", (MOVER, 'step("moved for good")\n	if lookAt', '_ = unix.Unlinkat(fd(m.trash), "x"+bookSuffix, 0)\n	if lookAt')),
    ("a book is unlinked on the way back", "TestLabNoCallRemovesABook", (MOVER, '	step("put back")\n', '	step("put back")\n	_ = unix.Unlinkat(fd(m.trash), "x"+bookSuffix, 0)\n')),
    ("a name of its own is changed later", "TestOnlyOwnFilesAreRemoved", (MOVER, "	m.saveState()\n	for", "	own := ownRecord(m.cfg.Marker)\n	own.name = m.cfg.Marker.book()\n	_ = removeOwn(m.trash, own)\n	for")),
    ("a name of its own comes from a struct without a type", "TestOnlyOwnFilesAreRemoved", (MOVER, "	m.saveState()\n	for", "	var own ownName = struct{ name string }{m.cfg.Marker.book()}\n	_ = removeOwn(m.trash, own)\n	for")),
    ("the last look at a name is gone", "TestBooksAreNotOwnFiles", (CHANGE, "if strings.HasSuffix(o.name, bookSuffix) {", 'if strings.HasSuffix(o.name, "/") {')),
    ("a function that removes is kept in a variable", "TestOnlyOwnFilesAreRemoved", (CHANGE, "	err := first.Sync()\n", "	remove := unix.Unlinkat\n	_ = remove(fd(first), \"x\", 0)\n	err := first.Sync()\n")),
    ("a file is opened for writing by a number", "TestOnlyOwnFilesAreRemoved", (LOOK, "openInside(trash, name.name, unix.O_RDONLY|unix.O_NONBLOCK)", "openInside(trash, name.name, 2)")),
    ("the owner is not compared", "TestOwnA2EveryRelation/ext4", (MOVER, "relationTo(*q.Owner).refusal(); why != \"\"", "relationTo(*q.Owner).refusal(); why == reasonOwnerActive")),
    ("the owner is not compared, during a change", "TestOwnA7ChangeWhileTrashing/ext4", (MOVER, "relationTo(*q.Owner).refusal(); why != \"\"", "relationTo(*q.Owner).refusal(); why == reasonOwnerActive")),
    ("an owner without a number will do", "TestOwnA3Form", (SERVE, 'if q.Number == "" || !q.Owner.valid() {', 'if q.Number == "" || q.Owner == nil {')),
    ("commands run at the same time", "TestOwnA15AtTheSameTime/ext4", (SERVE, "(int, answer) {\n	m.op.Lock()\n	defer m.op.Unlock()\n", "(int, answer) {\n")),
    ("only the number is compared", "TestOwnA1Relations", (OWNER, "owner.Compare(owner.ID(h.id), owner.ID(asking))", "owner.Compare(owner.ID(h.id), owner.ID{File: asking.File, Born: h.id.Born})")),
    ("a missing date is not seen", "TestOwnA1Relations", (OWNER, 'case asking.Born == "":', "case false:")),
    ("unsure is enough", "TestOwnA2EveryRelation/ext4", (OWNER, "	return reasonOwnerUnsure\n", '	return ""\n')),
    ("seen is not compared", "TestOwnA4Seen/ext4", (OWNER, "case seen != h.seen:", "case false:")),
    ("the last contact does not matter", "TestOwnA5OwnerAtWork", (CLOCK, "left, ago = max(left, ownerQuiet-d), &d", "ago = &d")),
    ("a contact that does not count is none at all", "TestOwnA5OwnerAtWork", (CLOCK, "	c.heardOf = now\n	if !counts {", "	if counts {\n		c.heardOf = now\n	}\n	if !counts {")),
    ("the time since it became ready does not matter", "TestOwnA6ReadyAgain", (CLOCK, "left = ownerQuiet - now.Sub(c.watched)", "left = 0")),
    ("not ready looks like no owner", "TestOwnA10NotReady", (MOVER, "		return relUnknown\n	}\n	return m.holder", "		return relUnset\n	}\n	return m.holder")),
    ("everyone's contact counts", "TestOwnA8OnlyTheOwnerCounts", (MOVER, "if m.relation(asking) == relOwn {\n		m.contact.heard", "if m.relation(asking) != relUnknown {\n		m.contact.heard")),
    ("status counts", "TestOwnA8OnlyTheOwnerCounts", (SERVE, 'mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, _ *http.Request) { reply', 'mux.HandleFunc("GET /v1/status", func(w http.ResponseWriter, _ *http.Request) { m.contact.heard(m.now(), true); reply')),
    ("the file is not read again", "TestOwnA17FileChanges", (SERVE, "		return\n	}\n	m.readHolder()\n}", "		return\n	}\n}")),
    ("a refused command does not take over what it read", "TestOwnA17FileChanges", (MOVER, "m.readHolder().relationTo(*q.Owner)", "readOwner(m.trash).relationTo(*q.Owner)")),
    ("the file is not read again after a failure", "TestOwnA18NotWritten/not confirmed", (MOVER, "	m.readHolder() // also after a failure: the file may have its new name all the same\n	if err != nil {", "	if err == nil {\n		m.readHolder()\n	} else {")),
    ("a change of owner bridges the gap", "TestOwnA9Time", (CLOCK, "c.last, c.heardOf, c.watched = time.Time{}, now, now", "c.heardOf, c.watched = now, now")),
    ("the owner is written over in place", "TestOwnA11Kill/ext4", (MOVER, "err := writeOwn(m.trash, ownOwner,", "_ = removeOwn(m.trash, ownOwner)\n	err := writeOwn(m.trash, ownOwner,")),
    ("return-all needs an owner", "TestOwnA12ReturnAll/ext4", (MOVER, "	if err := m.load(false); err != nil {", "	if err := m.load(false); err != nil || m.readHolder().state != holdSet {")),
    ("a used number asks for the owner", "TestOwnA14UsedNumbers", (MOVER, "	if e, bad := m.find(q.Number); bad != nil {\n		return *bad\n	} else if e != nil {\n		if e.ID", "	if why := m.readHolder().relationTo(*q.Owner).refusal(); why != \"\" {\n		return refuse(why)\n	}\n	if e, bad := m.find(q.Number); bad != nil {\n		return *bad\n	} else if e != nil {\n		if e.ID")),
    ("a tag is written", "TestOnlyOwnFilesAreRemoved", (OWNER, "	h.state, h.id, h.since =", "	_ = owner.Create(nil, owner.Tag{})\n	h.state, h.id, h.since =")),
    ("what cannot be read is taken for gone", "TestL14ByHand", (CATALOGUE, "		return bookUnclear, nil\n", "		return bookGone, nil\n")),
    ("a book that cannot be looked at is moved", "TestL14NotLookedAt", (CATALOGUE, "	case bookUnclear:\n		return TrashOutcome{Reason: textLook}, nil\n", "")),
    ("every request has numbers of its own", "TestLinkC8SentAgain", (CATALOGUE, "	return hex.EncodeToString(sum[:16])\n", "	_ = sum\n	return NewTrashNumber()\n")),
    ("a way to unlink is added", "TestOnlyOwnFilesAreRemoved", (SERVE, "func (m *Mover) tidy() {", "func (m *Mover) tidy() {\n	_ = os.Remove(m.cfg.Library)")),
]


def run(out: pathlib.Path, number: int, mutant: tuple) -> str:
    """What the test says about a broken mover. Without edits it has to pass: a lab
    that cannot run at all would seem to notice everything."""
    name, test, *edits = mutant
    copy = out / "mutants" / str(number)
    shutil.copytree(ROOT / "server", copy)
    for file, old, new in edits:
        path = copy / "internal" / "mover" / file
        text = path.read_text(encoding="utf-8")
        if text.count(old) != 1:
            return f"BROKEN {name}: found {text.count(old)} times: {old!r}"
        path.write_text(text.replace(old, new), encoding="utf-8")
    program = copy / "mover.test"
    env = {**os.environ, "CGO_ENABLED": "0"}
    built = subprocess.run(["go", "test", "-c", "-vet=off", "-tags", "nodynamic", "-o", program, "./internal/mover"], cwd=copy, env=env, capture_output=True, text=True)
    if built.returncode:
        return f"BROKEN {name}: does not build\n{built.stderr}"
    viewer = out / "viewer"
    if any(file == CATALOGUE for file, _, _ in edits):
        viewer = copy / "viewer"
        subprocess.run(["go", "build", "-tags", "nodynamic", "-o", viewer, "./cmd/media-mix-viewer"], cwd=copy, env=env, check=True)
    lab = copy / "lab"
    lab.mkdir()
    pattern = "/".join(f"^{part}$" for part in test.split("/"))
    ran = subprocess.run(
        ["sudo", "env", "MMV_LAB=1", f"MMV_LAB_DIR={lab}", f"MMV_LAB_VIEWER={viewer}", f"MMV_LAB_DOC={ROOT / 'docs' / 'mover.md'}", program, "-test.v", "-test.timeout", "4m", "-test.run", pattern],
        cwd=copy / "internal" / "mover", capture_output=True, text=True, errors="replace",
    )
    if "--- SKIP" in ran.stdout:
        return f"SKIPPED {name}: {test} cannot run here"
    if not edits:
        return "" if ran.returncode == 0 and "--- PASS: " in ran.stdout else f"BROKEN {test} fails for the mover as it is\n{ran.stdout[:3000]}\n...\n{ran.stdout[-3000:]}{ran.stderr[-1000:]}"
    if ran.returncode == 0:
        return f"MISSED {name}: {test} passes"
    if "--- FAIL: " + test.split("/")[0] not in ran.stdout:
        return f"BROKEN {name}: {test} did not fail as a test\n{ran.stdout[-2000:]}{ran.stderr[-2000:]}"
    if "only the clean-up failed: " in ran.stdout:
        return f"BROKEN {name}: {test} noticed nothing but a failed clean-up\n{ran.stdout[-2000:]}"
    said = [line.strip() for line in ran.stdout.splitlines() if "_test.go:" in line and "after the failure: " not in line]
    return f"caught {name}: {test}: {said[-1][:200] if said else ''}"


def main() -> int:
    out = pathlib.Path(sys.argv[1]).resolve()
    subprocess.run(["go", "build", "-tags", "nodynamic", "-o", out / "viewer", "./cmd/media-mix-viewer"], cwd=ROOT / "server", env={**os.environ, "CGO_ENABLED": "0"}, check=True)
    tests = sorted({m[1] for m in MUTANTS})
    work = MUTANTS + [("as it is", test) for test in tests]
    with ThreadPoolExecutor(3) as pool:
        results = [r for r in pool.map(lambda x: run(out, *x), enumerate(work)) if r]
    print("\n".join(results))
    return int(any(not r.startswith(("caught", "SKIPPED")) for r in results))


if __name__ == "__main__":
    sys.exit(main())

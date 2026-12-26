"""Break the mover on purpose, one way at a time, and check that its lab notices.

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
    ("Btrfs will do", "TestL10FileSystem/btrfs", (LOOK, "case unix.EXT4_SUPER_MAGIC,", "case unix.BTRFS_SUPER_MAGIC, unix.EXT4_SUPER_MAGIC,")),
    ("a file is put back and the rest forgotten", "TestL8SwapAndKill/ext4", (MOVER, "return m.putBack(e, parent, name)", "return m.failed(e, reasonChanged, nil)")),
    ("return-all trusts the records", "TestLabReturnAllRecounts", (MOVER, "ok := strings.CutSuffix(name, bookSuffix); ok && !left[n]", "ok := strings.CutSuffix(name, bookSuffix); ok && n == \"\"")),
    ("a start trusts the records", "TestLabReturnAllRecounts", (MOVER, "(e == nil || e.State.final())", "e == nil")),
    ("an older finished.jsonl will do", "TestLabOlderFinishedFile", (MOVER, "len(lines) < saved.Finished", "len(lines) < 0")),
    ("a mended record is not read again", "TestLabMendedRecord", (SERVE, "if err := m.load(true); err != nil {", "if err := error(nil); err != nil {")),
    ("others wait while an answer is written", "TestLabAnswersNotRead", (SERVE, "	reply(w, code, a)\n", "	m.op.Lock()\n	defer m.op.Unlock()\n	reply(w, code, a)\n")),
    ("an answer may take for ever", "TestLabAnswersNotRead", (SERVE, "WriteTimeout: writeLimit, ", "")),
    ("init loses the number", "TestLabInitNotConfirmed", (CHANGE, "return true, library.Sync()", "return false, library.Sync()")),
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
    ("a function that removes is kept in a variable", "TestOnlyOwnFilesAreRemoved", (CHANGE, "	err := first.Sync()\n", "	remove := unix.Unlinkat\n	_ = remove(fd(first), \"x\", 0)\n	err := first.Sync()\n")),
    ("a file is opened for writing by a number", "TestOnlyOwnFilesAreRemoved", (LOOK, "openInside(trash, name.name, unix.O_RDONLY|unix.O_NONBLOCK)", "openInside(trash, name.name, 2)")),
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
    lab = copy / "lab"
    lab.mkdir()
    pattern = "/".join(f"^{part}$" for part in test.split("/"))
    ran = subprocess.run(
        ["sudo", "env", "MMV_LAB=1", f"MMV_LAB_DIR={lab}", f"MMV_LAB_VIEWER={out / 'viewer'}", program, "-test.v", "-test.timeout", "4m", "-test.run", pattern],
        cwd=copy / "internal" / "mover", capture_output=True, text=True, errors="replace",
    )
    if "--- SKIP" in ran.stdout:
        return f"SKIPPED {name}: {test} cannot run here"
    if not edits:
        return "" if ran.returncode == 0 and "--- PASS: " in ran.stdout else f"BROKEN {test} fails for the mover as it is\n{ran.stdout[-3000:]}{ran.stderr[-1000:]}"
    if ran.returncode == 0:
        return f"MISSED {name}: {test} passes"
    if "--- FAIL: " + test.split("/")[0] not in ran.stdout:
        return f"BROKEN {name}: {test} did not fail as a test\n{ran.stdout[-2000:]}{ran.stderr[-2000:]}"
    said = [line.strip() for line in ran.stdout.splitlines() if "_test.go:" in line]
    return f"caught {name}: {test}: {said[0][:200] if said else ''}"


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

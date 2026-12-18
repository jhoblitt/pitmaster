# Compare the output every console block in README.md shows against the output
# readme.sh's Part A actually produced, in order. Object ids are normalised.
import re, sys, pathlib

readme = pathlib.Path(sys.argv[1]).read_text().splitlines()
log = pathlib.Path(sys.argv[2]).read_text().splitlines()

def norm(lines):
    out = []
    for l in lines:
        # An event id is a hex sha-256 and it is an object id like the rest: it
        # hashes the event's fields including the log tip it was appended at,
        # so it differs between two runs of the guide for the same reason a
        # commit id does. Widest first, or the shorter rules eat a prefix of it.
        l = re.sub(r'\b[0-9a-f]{64}\b', 'EVENTID', l.rstrip())
        l = re.sub(r'\b[0-9a-f]{40}\b', 'HASH', l)
        l = re.sub(r'\b[0-9a-f]{7,39}\b', 'SHORTHASH', l)
        out.append(l)
    while out and not out[-1]:
        out.pop()
    return out

# README: inside ```console blocks, "$ pitmaster ..." then output to next "$ " or end
expected = []
inb = False
cur = None
for l in readme:
    if l.startswith('```'):
        if inb and cur is not None:
            expected.append(cur); cur = None
        inb = l.strip() == '```console'
        continue
    if not inb:
        continue
    if l.startswith('$ '):
        if cur is not None:
            expected.append(cur); cur = None
        if l.startswith('$ pitmaster '):
            cur = {'cmd': l[2:], 'out': []}
        continue
    if cur is not None:
        # a command continued with a trailing backslash is still the command
        if cur['out'] == [] and cur['cmd'].endswith('\\'):
            cur['cmd'] = cur['cmd'][:-1] + l.strip()
            continue
        if cur['cmd'].endswith('\\'):
            cur['cmd'] = cur['cmd'][:-1] + l.strip()
            continue
        cur['out'].append(l)
if cur is not None:
    expected.append(cur)
# drop "echo $?" assertions, already covered by readme.sh's exit checks
expected = [e for e in expected if e['cmd'].startswith('pitmaster ')]

# log: "\n$ pitmaster ..." then output to "[exit N]"
actual = []
i = 0
while i < len(log):
    if log[i].startswith('$ pitmaster '):
        cmd = log[i][2:]
        out = []
        i += 1
        while i < len(log) and not log[i].startswith('[exit '):
            out.append(log[i]); i += 1
        actual.append({'cmd': cmd, 'out': out})
    i += 1
# Part A only: it ends at the first "Part B" banner
cut = next((n for n, l in enumerate(log) if 'Part B' in l), len(log))
counted = 0
partA = []
i = 0
while i < cut:
    if log[i].startswith('$ pitmaster '):
        cmd = log[i][2:]
        out = []
        i += 1
        while i < cut and not log[i].startswith('[exit '):
            out.append(log[i]); i += 1
        partA.append({'cmd': cmd, 'out': out})
    i += 1

print(f"README console commands: {len(expected)}   Part A commands: {len(partA)}")
bad = 0
for n, (e, a) in enumerate(zip(expected, partA)):
    eo = norm(e['out'])
    if eo == ['...']:
        print(f"{n:3} elided   {e['cmd'][:60]}")
        continue
    ao = norm(a['out'])
    if eo and eo[-1] == '...':
        ao = ao[:len(eo) - 1] + ['...']
    if eo != ao:
        bad += 1
        print(f"{n:3} MISMATCH {e['cmd'][:60]}")
        import difflib
        for d in difflib.unified_diff(eo, ao, 'README', 'actual', lineterm='', n=1):
            print('     ' + d)
    else:
        print(f"{n:3} ok       {e['cmd'][:60]}")
if len(expected) != len(partA):
    print(f"!! command count differs: README {len(expected)}, run {len(partA)}")
    bad += 1
print(f"\n{bad} mismatches")
sys.exit(1 if bad else 0)

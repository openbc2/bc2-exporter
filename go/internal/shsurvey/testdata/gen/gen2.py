import sys, os, json, random, math, re, collections, hashlib, struct, gzip, time
SC = r'../prototype/tools/shader_survey'
sys.path.insert(0, SC)
import sym, drive, emu, fam, ext, surface, glsl_py

D = drive.D
idx = drive.index()


def sha(s):
    return hashlib.sha1(s.encode('utf8')).hexdigest()[:16]


def fl(x):
    return 'nan' if x != x else struct.pack('<d', x).hex()


def lst(v):
    return 'None' if v is None else ','.join(str(x) for x in v)


def mat_digest(key, vf):
    try:
        mat = surface.Material(key, vertex_factors=vf)
    except surface.Unsupported as e:
        return 'U:' + str(e)
    except Exception as e:
        return 'X:' + type(e).__name__
    rows = drive.parse_material(idx[key.casefold()][0])
    at = drive.alpha_tested(rows)
    head = '|'.join([mat.analysed['ps'], str(mat.analysed['vs']), str(mat.unlit()), str(mat.alpha_texture()), lst(mat.out), str(at),
                     str(len(sym.LIST))])
    sig = mat.analysed['sig']
    head += '|' + '/'.join(m + ':' + ';'.join('+'.join(l) for l in sig[m]) for m in ('fam', 'loose', 'strict'))
    try:
        g = mat.generate(alpha_test=at)
    except surface.Unsupported as e:
        return head + '|GU:' + str(e)
    except Exception as e:
        return head + '|GX:' + type(e).__name__
    parts = ['\n'.join(g['statements'])]
    parts.append(';'.join(k + '=' + ('None' if v is None else ','.join(v)) for k, v in g['outputs'].items()))
    parts.append(lst(g['slots']) + ' ' + ' '.join(str(g[k]) for k in ('uses_world', 'uses_normal', 'blended', 'uses_time', 'uses_fade')) + ' ' + str(g['cutout']))
    parts.append(';'.join('%d:%s:%s' % (s['register'], s['texture'], s['ctab']) for s in g['samplers']))
    parts.append(str(len(sym.LIST)))
    parts.append(';'.join(k + '=' + lst(v) for k, v in g['terms'].items()))
    sc = []
    for (reg, c0, c1) in mat.sampled:
        try:
            r = mat.simple_coordinate(c0, c1)
            sc.append('N' if r is None else '%d:%s' % (r[0], fl(r[1])))
        except surface.Unsupported as e:
            sc.append('U:' + str(e))
    parts.append(';'.join(sc))
    parts.append(';'.join('%d,%d,%d' % k for k in mat.sampled))
    return head + '|' + sha('\x00'.join(parts))


def tex_fn(sampler, coord, kind):
    reg = int(sampler[1:])
    res = []
    for c in range(4):
        x = coord[0] * 0.37 + coord[1] * 0.11 + reg * 0.13 + c * 0.07
        res.append(x - math.floor(x) if math.isfinite(x) else 0.5)
    return res


def emu_digest(f):
    path = D + 'shaders/' + f
    try:
        prog = emu.Prog(path)
    except Exception as e:
        return 'P:' + type(e).__name__
    seed = int(re.findall(r'\d+', f)[0]) + (1000000 if f.startswith('vs') else 0)
    r2 = random.Random(seed)
    out = []
    for t in range(3):
        inputs = {reg: [r2.uniform(-2, 2) for _ in range(4)] for reg, _ in prog.dcl.items() if reg.startswith('v')}
        for name, (kind, register, count) in prog.ctab.items():
            if kind == 'float4':
                for k in range(count):
                    inputs['c%d' % (register + k)] = [r2.uniform(-2, 2) for _ in range(4)]
        try:
            regs = emu.run(prog, inputs, tex_fn if f.startswith('ps_') else None)
            out.append(';'.join(k + ':' + ','.join(fl(x) for x in regs[k]) for k in sorted(regs) if k.startswith('o')))
        except Exception as e:
            out.append('E:' + type(e).__name__)
    return sha('|'.join(out)) + ' ' + ''.join('E' if o.startswith('E:') else '.' for o in out)


res = {}
t0 = time.time()
res['materials'] = {k: [mat_digest(idx[k][1], False), mat_digest(idx[k][1], True)] for k in sorted(idx)}
print('materials', time.time() - t0, file=sys.stderr)
files = sorted(f for f in os.listdir(D + 'shaders') if f.endswith('.txt'))
res['emu'] = {f: emu_digest(f) for f in files}
print('emu', time.time() - t0, file=sys.stderr)
dr = {}
for f in files:
    if f.startswith('ps_'):
        try:
            c = drive.colour_less(f)
        except Exception as e:
            c = 'X'
        try:
            a = drive.alpha_written(f)
        except Exception as e:
            a = 'X'
        dr[f] = '%s %s %s' % (c, a, drive.depth_only(f))
res['drive'] = dr
print('drive', time.time() - t0, file=sys.stderr)
with gzip.open(sys.argv[1], 'wt', encoding='utf8') as fh:
    json.dump(res, fh)

import sys, os, json, random, math, re, collections
SC = r'../prototype/tools/shader_survey'
sys.path.insert(0, SC)
import sym, drive, emu, fam, ext, surface, glsl_py

D = drive.D
idx = drive.index()
keys = sorted(idx)
rng = random.Random(2024)

# ---- pick materials: spread over families
fams = collections.defaultdict(list)
for k in keys:
    p = idx[k][1].split('/')
    fams['/'.join(p[:2])].append(k)
chosen = []
for f, lst in sorted(fams.items()):
    n = {'Objects/Weapons': 14, 'Objects/Objects': 10, 'Objects/Buildings': 10, 'Characters/US': 8, 'Characters/RUS': 6,
         'Terrains/MP_006': 4, 'Objects/Street_Objects': 5, 'Objects/Mesh_Particles': 5, 'Objects/Vehicles': 6,
         'Objects/Vegetation': 4}.get(f, 1)
    chosen += rng.sample(lst, min(n, len(lst)))
print(len(chosen), 'materials', file=sys.stderr)


def hx(x):
    return float(x).hex()


def node_text(n):
    return sym.show(n)


def kind_repr(t):
    return [x if not isinstance(x, float) else hx(x) for x in t]


out = {'materials': []}
for key in chosen:
    rec = {'key': key}
    for vf in (False, True):
        r = {}
        try:
            mat = surface.Material(idx[key][1] if False else key, vertex_factors=vf)
            ana = mat.analysed
            r['ps'], r['vs'] = ana['ps'], ana['vs']
            r['sig'] = {m: [list(l) for l in v] for m, v in ana['sig'].items()}
            r['nsamplers'] = ana['nsamplers']
            r['used'] = ana['usedsamplers']
            r['nodes_after_init'] = len(sym.LIST)
            r['unlit'] = mat.unlit()
            r['alpha_texture'] = mat.alpha_texture()
            r['out_show'] = [sym.show(n) for n in mat.out]
            r['out_ids'] = list(mat.out)
            row = idx[key.casefold()]
            rows = drive.parse_material(row[0])
            at = drive.alpha_tested(rows)
            r['alpha_tested'] = at
            try:
                g = mat.generate(alpha_test=at)
                r['gen'] = dict(statements=g['statements'], outputs=g['outputs'], output_keys=list(g['outputs']), slots=g['slots'],
                                uses_world=g['uses_world'], uses_normal=g['uses_normal'], blended=g['blended'], uses_time=g['uses_time'],
                                uses_fade=g['uses_fade'], cutout=g['cutout'], samplers=g['samplers'], nodes=len(sym.LIST),
                                terms={k: v for k, v in g['terms'].items()}, term_keys=list(g['terms']))
                r['sampled'] = [list(k) for k in mat.sampled]
                sc = []
                for (reg, c0, c1) in mat.sampled:
                    try:
                        sc.append(mat.simple_coordinate(c0, c1))
                    except surface.Unsupported as e:
                        sc.append('U:' + str(e))
                r['simple'] = [x if not isinstance(x, tuple) else [x[0], hx(x[1])] for x in sc]
            except surface.Unsupported as e:
                r['gen_unsupported'] = str(e)
        except surface.Unsupported as e:
            r['unsupported'] = str(e)
        except Exception as e:
            r['exception'] = type(e).__name__ + ': ' + str(e)
        rec['vf' if vf else 'plain'] = r
    out['materials'].append(rec)

# ---- ps / vs files for emu + sym
psfiles = sorted(f for f in os.listdir(D + 'shaders') if f.endswith('.txt') and f.startswith('ps_'))
vsfiles = sorted(f for f in os.listdir(D + 'shaders') if f.endswith('.txt') and f.startswith('vs_'))
sel_ps = rng.sample(psfiles, 60)
sel_vs = rng.sample(vsfiles, 20)


def tex_fn(sampler, coord, kind):
    reg = int(sampler[1:])
    res = []
    for c in range(4):
        x = coord[0] * 0.37 + coord[1] * 0.11 + reg * 0.13 + c * 0.07
        res.append(x - math.floor(x) if math.isfinite(x) else 0.5)
    return res


emu_out = []
for f in sel_ps + sel_vs:
    rec = {'file': f}
    path = D + 'shaders/' + f
    try:
        prog = emu.Prog(path)
    except Exception as e:
        rec['prog_error'] = type(e).__name__
        emu_out.append(rec)
        continue
    rec['ctab'] = [[n, v[0], v[1], v[2]] for n, v in prog.ctab.items()]
    rec['dcl'] = list(prog.dcl.items())
    rec['defs'] = {k: [hx(x) for x in v] for k, v in prog.defs.items()}
    rec['nins'] = len(prog.ins)
    r2 = random.Random(hash(f) & 0 or len(f) * 7 + int(re.findall(r'\d+', f)[0]))
    trials = []
    for t in range(3):
        inputs = {reg: [r2.uniform(-2, 2) for _ in range(4)] for reg, _ in prog.dcl.items() if reg.startswith('v')}
        for name, (kind, register, count) in prog.ctab.items():
            if kind == 'float4':
                for k in range(count):
                    inputs['c%d' % (register + k)] = [r2.uniform(-2, 2) for _ in range(4)]
        tr = {'inputs': {k: [hx(x) for x in v] for k, v in inputs.items()}}
        try:
            regs = emu.run(prog, inputs, tex_fn if f.startswith('ps_') else None)
            tr['regs'] = {k: [hx(x) for x in v] for k, v in regs.items() if k[0] in 'oa' or k.startswith('r')}
        except Exception as e:
            tr['error'] = type(e).__name__
        trials.append(tr)
    rec['trials'] = trials
    emu_out.append(rec)
out['emu'] = emu_out

# ---- sym loads
sym_out = []
for f in sel_ps[:40]:
    sym.NODES.clear(); sym.LIST.clear()
    sym.ZERO = sym.lit(0); sym.ONE = sym.lit(1); sym.UNK = sym.mk('unk')
    rec = {'file': f}
    try:
        m, samp, txt = sym.load_ps(D + 'shaders/' + f)
        rec['samp'] = {str(k): v for k, v in samp.items()}
        rec['nodes'] = len(sym.LIST)
        rec['reg'] = {k: [sym.show(n) for n in v] for k, v in m.reg.items() if k.startswith('oC') or k.startswith('r0')}
        rec['reg_ids'] = {k: list(v) for k, v in m.reg.items()}
        rec['list_head'] = [kind_repr(t) for t in sym.LIST[:40]]
    except Exception as e:
        rec['error'] = type(e).__name__
    sym_out.append(rec)
for f in sel_vs:
    sym.NODES.clear(); sym.LIST.clear()
    sym.ZERO = sym.lit(0); sym.ONE = sym.lit(1); sym.UNK = sym.mk('unk')
    rec = {'file': f, 'vs': True}
    try:
        m, outs, decl = sym.load_vs(D + 'shaders/' + f)
        rec['nodes'] = len(sym.LIST)
        rec['outs'] = {str(k): v for k, v in outs.items()}
        rec['decl'] = decl
        rec['reg_ids'] = {k: list(v) for k, v in m.reg.items()}
        rec['reg'] = {k: [sym.show(n) for n in v] for k, v in m.reg.items() if k.startswith('o')}
    except Exception as e:
        rec['error'] = type(e).__name__
    sym_out.append(rec)
out['sym'] = sym_out

# ---- drive
drv = []
for f in rng.sample(psfiles, 80):
    d = {'ps': f, 'depth_only': drive.depth_only(f), 'pointlight': drive.has_pointlight(f)}
    try:
        d['colour_less'] = drive.colour_less(f)
    except Exception as e:
        d['colour_less_exc'] = type(e).__name__
    try:
        d['alpha_written'] = drive.alpha_written(f)
    except Exception as e:
        d['alpha_written_exc'] = type(e).__name__
    drv.append(d)
out['drive'] = drv
mats = []
for key in chosen:
    rows = drive.parse_material(idx[key][0])
    pm = drive.pick_main(rows)
    mats.append({'key': key, 'file': idx[key][0], 'rows': [dict(row=r['row'], variant=r['variant'], ps=r['ps'], vs=r['vs'],
                 tex=[[k, v[0], v[1]] for k, v in r['tex'].items()], flags=r['flags']) for r in rows],
                 'alpha_tested': drive.alpha_tested(rows), 'zpass': [drive.z_pass(r) for r in rows], 'pick_main': pm['row'] if pm else None})
out['drive_mats'] = mats
out['index_size'] = len(idx)
out['index_sample'] = {k: list(idx[k]) for k in chosen[:10]}

# ---- numeric helpers
misc = {'g4': [], 'repr': [], 'round': [], 'sum': [], 'isclose': []}
r3 = random.Random(7)
vals = [0.0, -0.0, 1.0, 1e-5, 1e-4, 123456.0, 99999.9, 0.00012345, 1e16, 1e17, 5e-324, 1.7976931348623157e308, 100.0, 1234.5, 0.5, 1/3, 2/3, 1e300, 12345678.9, 0.0001]
for _ in range(300):
    vals.append(r3.uniform(-1, 1) * 10 ** r3.randint(-8, 12))
for v in vals:
    misc['g4'].append([hx(v), '%.4g' % v])
    misc['repr'].append([hx(v), repr(float(v))])
    misc['round'].append([hx(v), hx(round(v, 3)), hx(round(v, 9)), hx(round(v, 12))])
for _ in range(400):
    n = r3.randint(1, 6)
    xs = [r3.uniform(-1, 1) * 10 ** r3.randint(-8, 8) for _ in range(n)]
    misc['sum'].append([[hx(x) for x in xs], hx(sum(xs))])
for _ in range(300):
    a = r3.uniform(-5, 5); b = a * (1 + r3.choice([0, 1e-10, 1e-8, 1e-12]) * r3.random())
    misc['isclose'].append([hx(a), hx(b), math.isclose(a, b)])
out['misc'] = misc

# ---- glsl execute with python_helpers (no trig in the texture)
glsl = []
for rec in out['materials']:
    r = rec['plain']
    if 'gen' not in r:
        continue
    g = r['gen']
    env = glsl_py.python_helpers(lambda reg, u, v: [min(1.0, max(0.0, 0.5 + 0.1 * reg + 0.2 * u - 0.1 * v + 0.05 * c)) for c in range(4)])
    for reg in range(16):
        env['uT%d' % reg] = reg
    for s in g['slots']:
        env['s%d' % s] = glsl_py.Vec(0.25 + s / 100, 0.75)
    env['wp'] = glsl_py.Vec(1.5, 2.5, -3.5)
    env['wn'] = glsl_py.Vec(0.0, 1.0, 0.0)
    env['uTime'] = 12.5
    env['fade'] = 0.4
    res = {'key': rec['key']}
    try:
        glsl_py.execute(g['statements'], env)
        res['outputs'] = {k: [hx(eval(t, {'__builtins__': {}}, env)) for t in v] for k, v in g['outputs'].items() if v is not None}
        if g['cutout']:
            res['cutout'] = hx(eval(g['cutout'], {'__builtins__': {}}, env))
    except Exception as e:
        res['error'] = type(e).__name__
    glsl.append(res)
out['glsl'] = glsl

json.dump(out, open(sys.argv[1], 'w'))
print('done', file=sys.stderr)

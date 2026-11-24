"""Renderable proposal only: does not change the active content release."""
import json
from collections import deque
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
PUBLIC = '../../../web/public'
ORIGINAL = '../../../../reference/Bombers-Client-New/src/engine/content/locations/l01/map'
SPAWNS = [(0, 0), (0, 10), (16, 0), (16, 10)]


def layout(open_arena):
    rows = []
    for y in range(11):
        row = []
        for x in range(17):
            dx, dy = min(x, 16 - x), min(y, 10 - y)
            safe = dx + dy <= 2
            wall = (dx in (3, 4) and dy in (2, 3)) or (y == 5 and 7 <= x <= 9) if open_arena else x % 2 == 1 and y % 2 == 1
            crate = (dx + dy) % 3 == 0 if open_arena else (dx + dy) % 3 != 1
            row.append('#' if wall else '+' if crate and not safe else '.')
        rows.append(''.join(row))
    return rows


def validate(rows):
    assert len(rows) == 11 and all(len(row) == 17 for row in rows)
    assert rows == rows[::-1] and all(row == row[::-1] for row in rows)
    assert sum(row.count('+') for row in rows) >= 33
    def reachable(start, blocked):
        found, queue = {start}, deque([start])
        while queue:
            x, y = queue.popleft()
            for nx, ny in [(x-1,y), (x+1,y), (x,y-1), (x,y+1)]:
                if 0 <= nx < 17 and 0 <= ny < 11 and rows[ny][nx] not in blocked and (nx,ny) not in found:
                    found.add((nx,ny)); queue.append((nx,ny))
        return found
    connected = reachable(SPAWNS[0], '#')
    assert all(spawn in connected for spawn in SPAWNS)
    assert len(connected) == sum(cell != '#' for row in rows for cell in row)
    for x,y in SPAWNS:
        assert rows[y][x] == '.'
        assert any(abs(nx-x)+abs(ny-y) > 1 for nx,ny in reachable((x,y),'#+'))
    return {name: sum(row.count(symbol) for row in rows) for name, symbol in [('walls','#'),('crates','+'),('floor','.')]} 


maps = []
for number, opened in [(1,False),(2,True)]:
    rows = layout(opened)
    maps.append({'code': f'castle-{number}', 'location_code': 'castle', 'width':17, 'height':11,
                 'rows': rows, 'spawns': [{'column':x,'row':y} for x,y in SPAWNS],
                 'hidden_bonus_quotas': {'capacity':8,'power':8,'speed':8,'heal':4,'gold':5},
                 'proposal_stats': validate(rows)})
(HERE/'maps.proposed.json').write_text(json.dumps({'status':'approved_2026-09-25','maps':maps}, ensure_ascii=False, indent=2)+'\n')


def arena(value):
    tiles = ''.join(f'<i class="cell {"wall" if cell == "#" else "crate" if cell == "+" else "floor"}"></i>' for row in value['rows'] for cell in row)
    spawns = ''.join(f'<b class="spawn" style="left:{x*40+20}px;top:{y*40+20}px">{i+1}</b>' for i,(x,y) in enumerate(SPAWNS))
    stats = value['proposal_stats']
    label = 'Галереи' if value['code']=='castle-1' else 'Открытая арена с островками стен'
    return f'<article><h2>Замок {value["code"][-1]} <span>{label}</span></h2><div class="arena">{tiles}{spawns}</div><p>{stats["walls"]} стен · {stats["crates"]} ящиков · {stats["floor"]} свободных клеток</p></article>'


heroes = ''
for sprite,name in [('fury-joe','Джо'),('r2-d3','R2-D3'),('zombie','Зомби')]:
    heroes += f'<div class="hero-row"><b>{name}</b>'
    for color,label in [('default','Исходный'),('scarlet','Алый'),('azure','Голубой'),('violet','Фиолетовый')]:
        heroes += f'<div class="hero-sample"><div class="hero"><img class="hero-body appearance-{color}" src="{PUBLIC}/sprites/{sprite}-base-down.png"><img src="{PUBLIC}/sprites/{sprite}-overlay-down.png"></div><span>{label}</span></div>'
    heroes += '</div>'

html = '''<!doctype html><html lang="ru"><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Замок — планировки на согласование</title>
<style>
@font-face{font-family:Original;src:url('../../../web/public/ui/fonts/GolosText-variable.ttf')}
*{box-sizing:border-box}body{margin:0;padding:30px;background:#211c17;color:#ffeeca;font:17px/1.4 Original,Georgia,serif}main{max-width:1440px;margin:auto}h1{font-size:30px;margin:0 0 8px}h2{font-size:23px;margin:0 0 10px}h2 span{font-size:16px;font-weight:normal;margin-left:12px;color:#d9c8a7}.note{margin:0 0 22px;color:#d9c8a7}.maps{display:flex;gap:24px;flex-wrap:wrap}article{width:680px}article p{margin:8px 0 24px;color:#d9c8a7}.arena{width:680px;height:440px;position:relative;display:grid;grid-template-columns:repeat(17,40px);grid-template-rows:repeat(11,40px);background:url("'''+ORIGINAL+'''/background.jpg") left top}.cell{width:40px;height:40px}.wall{background:url("'''+ORIGINAL+'''/wall1.png") center/40px 40px}.crate{background:url("'''+ORIGINAL+'''/box1.png") center/40px 40px}.spawn{position:absolute;transform:translate(-50%,-50%);width:25px;height:25px;background:#ffdd72;color:#30230d;border:1px solid #30230d;border-radius:50%;text-align:center;line-height:23px;font-family:sans-serif;font-size:16px}.samples{max-width:680px;background:url("'''+ORIGINAL+'''/background.jpg");padding:16px}.hero-row{display:flex;align-items:center;gap:24px}.hero-row>b{width:76px}.hero-sample{width:110px;text-align:center}.hero-sample span{font-size:14px;background:#211c17c9;padding:1px 4px}.hero{width:40px;height:40px;position:relative;margin:8px auto}.hero img{position:absolute;inset:0;width:40px;height:40px}.appearance-scarlet{filter:grayscale(1) sepia(1) saturate(3.5) hue-rotate(315deg) brightness(1.15)}.appearance-azure{filter:grayscale(1) sepia(1) saturate(2.5) hue-rotate(150deg) brightness(1.25)}.appearance-violet{filter:grayscale(1) sepia(1) saturate(2.5) hue-rotate(230deg) brightness(1.2)}.foot{max-width:1000px;color:#d9c8a7;font-size:15px}
</style><main><h1>Подземелья замка · две новые планировки</h1><p class="note">Предложение на согласование. Пол, стены и ящики — оригинальные ресурсы; сетки — новые. Размеры и правила боя прежние: 17 × 11 клеток, 2–4 участника.</p><section class="maps">'''+''.join(arena(m) for m in maps)+'''</section><h2>Существующие герои и расцветки на фоне замка</h2><section class="samples">'''+heroes+'''</section><p class="foot">Номера 1–4 показывают стартовые позиции только в этом макете. Расположение зеркально симметрично; у каждого старта есть путь ухода от первой обычной бомбы. После разрушения ящиков все проходимые клетки связаны. Набор скрытых бонусов прежний — 33, включая 5 золотых. Этот макет ещё не включён в игру.</p></main></html>'''
(HERE/'arenas.html').write_text(html)
print(json.dumps({'status':'proposal_validated','maps':[{ 'code':m['code'],**m['proposal_stats']} for m in maps]}))

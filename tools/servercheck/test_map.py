#!/usr/bin/env python3
"""Map executed baseline test IDs to exact new IDs and committed source files."""
import argparse
from collections import defaultdict
import io,json,re,subprocess,tarfile
from pathlib import Path

ROOT=Path(__file__).resolve().parents[2]
MODULE='github.com/Stasyamba/BombersOpensource/server'
# One old test asserted both catalog contents and HTTP operation-ID syntax.
# The accepted split keeps both original assertion groups at their real owner.
EXPLICIT_SPLITS = {
    MODULE+'/internal/playable::TestAcceptedCatalogAndOperationIDs': [
        MODULE+'/internal/app::TestAcceptedCatalogAndOperationIDs',
        MODULE+'/internal/transport::TestAcceptedCatalogAndOperationIDs',
    ],
}
# R5 removes the mutable mirror fields themselves. Their divergence is no longer
# representable. Keep every original field case as a test that the single record
# survives Step; separate success/rejection tests cover independent value ownership.
PLAYER_RECORD_REASON = (
    'Mutable mirror divergence is unrepresentable after R5. The same field case '
    'now proves that Step retains the authoritative Player record. Success and '
    'rejected-result deep-copy tests separately preserve value ownership; R1 '
    'goldens preserve externally observable mechanics.'
)
EXPLICIT_REPLACEMENTS = {
    MODULE+'/internal/simulation/world::TestStep_G13K03RejectsDivergentCanonicalAdapters/'+field:
    MODULE+'/internal/game::TestStep_G13K03UsesOneCanonicalPlayerRecord/'+field
    for field in ('alive', 'charges', 'effects', 'hp', 'range', 'speed')
}

def source_index(revision):
    archive=subprocess.check_output(['git','archive',revision,'server'],cwd=ROOT)
    index={}
    with tarfile.open(fileobj=io.BytesIO(archive)) as tar:
        for member in tar:
            if not member.isfile() or not member.name.endswith('_test.go'):
                continue
            content=tar.extractfile(member).read().decode()
            package=MODULE+'/'+str(Path(member.name).parent.relative_to('server'))
            if package.endswith('/.'):
                package=package[:-2]
            for match in re.finditer(r'^func ((?:Test|Fuzz|Example)\w*)\s*\(',content,re.M):
                key=package+'::'+match.group(1)
                if key in index:
                    raise ValueError('ambiguous source function '+key)
                index[key]={'file':member.name,'line':content.count('\n',0,match.start())+1}
    return index

def file_for(index,identity):
    package,name=identity.split('::',1)
    return index[package+'::'+name.split('/')[0]]

def suites(receipt):
    return {c['name']:c['cases']['tests'] for c in receipt['checks']
            if c.get('name') in ('go-unit','go-integration')}

def main():
    parser=argparse.ArgumentParser(); parser.add_argument('before'); parser.add_argument('after'); parser.add_argument('output')
    args=parser.parse_args(); before=json.loads(Path(args.before).read_text()); after=json.loads(Path(args.after).read_text())
    old_revision=before['source_revision']; new_revision=after['source_revision']
    old_index=source_index(old_revision); new_index=source_index(new_revision)
    old_suites=suites(before); new_suites=suites(after)
    rows=[]; added=[]
    for suite,old_ids in old_suites.items():
        new_ids=new_suites[suite]; by_name=defaultdict(list)
        for identity in new_ids:
            by_name[identity.split('::',1)[1]].append(identity)
        # Preserve exact package matches before pairing moved test identities.
        same=set(old_ids)&set(new_ids)
        for identity in same:
            by_name[identity.split('::',1)[1]].remove(identity)
        pending=defaultdict(list)
        for identity in old_ids:
            if identity not in same:
                pending[identity.split('::',1)[1]].append(identity)
        pairs=[(identity,identity) for identity in same]
        for name,ids in pending.items():
            matches=by_name[name]
            if len(ids)==1 and ids[0] in EXPLICIT_REPLACEMENTS:
                target=EXPLICIT_REPLACEMENTS[ids[0]]
                target_name=target.split('::',1)[1]
                if target not in by_name[target_name]:
                    raise ValueError('Explicit replacement did not execute: '+target)
                by_name[target_name].remove(target)
                pairs.append((ids[0],target))
            elif len(ids)==1 and ids[0] in EXPLICIT_SPLITS and set(matches)==set(EXPLICIT_SPLITS[ids[0]]):
                pairs.append((ids[0], sorted(matches)))
            elif len(ids)==1 and len(matches)==1:
                pairs.append((ids[0], matches[0]))
            else:
                raise ValueError(f'Explicit mapping needed in {suite}: {ids} -> {matches}')
            by_name[name]=[]
        for old_id,new_id in sorted(pairs):
            row={'suite':suite,'old_id':old_id,'old_source':file_for(old_index,old_id),'package_moved':old_id!=new_id}
            if isinstance(new_id,list):
                row['new_targets']=[{'id':identity,'source':file_for(new_index,identity)} for identity in new_id]
                row['mapping_reason']='Catalog assertions moved to app; operation-ID assertions moved to transport. Both original assertion groups preserved.'
            else:
                row.update(new_id=new_id,new_source=file_for(new_index,new_id))
                if old_id in EXPLICIT_REPLACEMENTS:
                    row['mapping_reason']=PLAYER_RECORD_REASON
            rows.append(row)
        for matches in by_name.values():
            for identity in matches:
                added.append({'suite':suite,'id':identity,'source':file_for(new_index,identity)})
    output={'baseline_revision':old_revision,'candidate_revision':new_revision,
            'method':'Exact executed leaf IDs from complete receipts. Preserve exact matches first; pair only unique unchanged test/subtest names. Explicit catalog/operation-ID split preserves both assertion groups. Six R5 mirror-divergence cases are explicitly superseded by single-record field cases, with the reason on each row. Other missing or ambiguous mappings fail. File and declaration line read from committed source at each revision. Tagged repetitions are separate suite rows, not unique tests.',
            'preserved':len(rows),'package_moves':sum(r['package_moved'] for r in rows),'added':added,'mapping':rows}
    Path(args.output).write_text(json.dumps(output,ensure_ascii=False,indent=2)+'\n')
    print(json.dumps({key:output[key] for key in ['baseline_revision','candidate_revision','preserved','package_moves']}))

if __name__=='__main__': main()

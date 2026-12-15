import {TestBed} from '@angular/core/testing';
import {provideRouter} from '@angular/router';
import {MatDialog} from '@angular/material/dialog';
import {of, throwError} from 'rxjs';
import {AuthService, ConfigApiService} from '../../../../core';
import {OosSeedsApiService} from '../../../../core/api/oos-seeds-api.service';
import {ConfigObject, Kind} from '../../../../shared/models/config';
import {DiscoveredComponent} from './discovered.component';

describe('Discovered seeds', () => {
  const assignment = {entityId: 'entity', jobIds: ['job']};
  const rows = ['one', 'two'].map(id => ({
    id, meta: {name: 'https://' + id + '.example/', label: [{key: 'execution-id', value: id}],
      created: {seconds: 1n, nanos: 0}, createdBy: 'ooshandler'},
  }));
  const cursor = {id: 'two', created: rows[1].meta.created};
  const list = vi.fn();
  const remove = vi.fn();
  const save = vi.fn();
  const open = vi.fn();
  const canCreate = vi.fn();
  const isCurator = vi.fn();

  beforeEach(async () => {
    list.mockReset().mockResolvedValue({seeds: rows, next: cursor});
    remove.mockReset().mockImplementation(items => Promise.resolve({results: items.map(({id}) => ({id}))}));
    save.mockReset().mockImplementation(draft => of({...draft, id: 'saved-' + draft.meta.name}));
    open.mockReset().mockReturnValue({afterClosed: () => of(assignment)});
    canCreate.mockReset().mockReturnValue(true);
    isCurator.mockReset().mockReturnValue(true);
    await TestBed.configureTestingModule({
      imports: [DiscoveredComponent],
      providers: [
        provideRouter([]),
        {provide: OosSeedsApiService, useValue: {list, delete: remove}},
        {provide: ConfigApiService, useValue: {save}},
        {provide: AuthService, useValue: {canCreate, isCurator, isOperator: () => false, isAdmin: () => false}},
        {provide: MatDialog, useValue: {open}},
      ],
    }).compileComponents();
  });

  async function selectedPage() {
    const fixture = TestBed.createComponent(DiscoveredComponent);
    await fixture.whenStable();
    const page = fixture.componentInstance;
    page.toggle(page.rows(), true);
    return page;
  }

  it('creates independent drafts with the original URL and labels, without discovery IDs or audit fields', async () => {
    const page = await selectedPage();
    await page.act('create');
    expect(save).toHaveBeenCalledTimes(2);
    for (const [index, [draft]] of save.mock.calls.entries()) {
      const proto = ConfigObject.toProto(draft);
      expect(proto.id).toBe('');
      expect(proto.kind).toBe(Kind.SEED);
      expect(proto.apiVersion).toBe('v1');
      expect(proto.meta.name).toBe(rows[index].meta.name);
      expect(proto.meta.created).toBeUndefined();
      expect(proto.meta.createdBy).toBe('');
      expect(proto.meta.label).toMatchObject(rows[index].meta.label);
      expect(proto.spec.value).toMatchObject({
        entityRef: {kind: Kind.CRAWLENTITY, id: 'entity'}, jobRef: [{kind: Kind.CRAWLJOB, id: 'job'}],
      });
    }
    expect(remove).toHaveBeenCalledWith(rows);
    expect(page.created()).toHaveLength(2);
    expect(page.rows()).toEqual([]);
  });

  it('only deletes confirmed saves and keeps an uncertain row for review', async () => {
    const page = await selectedPage();
    save.mockReturnValueOnce(of(null));
    await page.act('create');
    expect(remove).toHaveBeenCalledWith([rows[1]]);
    expect(page.rows()).toEqual([rows[0]]);
    expect(page.errors.get('one')).toContain('unconfirmed');
    expect(page.selected.size).toBe(0);
    expect(save).toHaveBeenCalledTimes(2);
  });

  it('never retries or deletes after a transport error', async () => {
    const page = await selectedPage();
    page.toggle([page.rows()[1]], false);
    save.mockReturnValueOnce(throwError(() => new Error('timeout')));
    await page.act('create');
    expect(save).toHaveBeenCalledTimes(1);
    expect(remove).not.toHaveBeenCalled();
    expect(page.rows()).toEqual(rows);
  });

  it('retains links to saved seeds when cleanup fails', async () => {
    const page = await selectedPage();
    remove.mockRejectedValueOnce(new Error('unavailable'));
    await page.act('create');
    expect(page.message()).toContain('Cleanup failed');
    expect(page.created()).toHaveLength(2);
    expect(page.selected.size).toBe(0);
    expect(page.rows()).toEqual([]);
  });

  it('allows a consultant to create one unassigned seed without deleting the discovery', async () => {
    isCurator.mockReturnValue(false);
    open.mockReturnValue({afterClosed: () => of({entityId: '', jobIds: []})});
    const page = await selectedPage();
    page.toggle([page.rows()[1]], false);
    await page.act('create');
    expect(save).toHaveBeenCalledTimes(1);
    const seed = ConfigObject.toProto(save.mock.calls[0][0]).spec;
    expect(seed.case).toBe('seed');
    if (seed.case === 'seed') {
      expect(seed.value.entityRef).toBeUndefined();
      expect(seed.value.jobRef).toEqual([]);
    }
    expect(remove).not.toHaveBeenCalled();
    expect(page.message()).toContain('retained');
  });

  it('deletes selected discoveries without saving and reports stale entries', async () => {
    const page = await selectedPage();
    const confirm = vi.spyOn(window, 'confirm').mockReturnValue(true);
    try {
      remove.mockResolvedValueOnce({results: [{id: 'one'}, {id: 'two', skipped: true}]});
      await page.act('delete');
      expect(remove).toHaveBeenCalledWith(rows);
      expect(save).not.toHaveBeenCalled();
      expect(page.message()).toContain('Skipped 1');
      expect(page.rows()).toEqual([]);
    } finally {
      confirm.mockRestore();
    }
  });

  it('leaves discoveries untouched when the assignment dialog is canceled', async () => {
    const page = await selectedPage();
    open.mockReturnValue({afterClosed: () => of(undefined)});
    await page.act('create');
    expect(save).not.toHaveBeenCalled();
    expect(remove).not.toHaveBeenCalled();
    expect(page.rows()).toEqual(rows);
  });

  it('keeps read-only browsing free of save and delete actions', async () => {
    canCreate.mockReturnValue(false);
    isCurator.mockReturnValue(false);
    const page = await selectedPage();
    await page.act('create');
    await page.act('delete');
    expect(open).not.toHaveBeenCalled();
    expect(save).not.toHaveBeenCalled();
    expect(remove).not.toHaveBeenCalled();
  });

  it('clears stale rows and selections on a failed new search', async () => {
    const page = await selectedPage();
    list.mockRejectedValueOnce(new Error('lookup failed'));
    page.hostname = 'example.org';
    await page.load();
    expect(list).toHaveBeenLastCalledWith(undefined, 'example.org');
    expect(page.selected.size).toBe(0);
    expect(page.rows()).toEqual([]);
    expect(page.next).toBeUndefined();
  });

  it('pages by the last returned cursor and clears page selections', async () => {
    const page = await selectedPage();
    await page.load('next');
    expect(list).toHaveBeenLastCalledWith(cursor, '');
    expect(page.selected.size).toBe(0);
    await page.load('back');
    expect(list).toHaveBeenLastCalledWith(undefined, '');
  });
});

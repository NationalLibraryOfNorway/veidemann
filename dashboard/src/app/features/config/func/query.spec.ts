import {TestBed} from '@angular/core/testing';
import {convertToParamMap, provideRouter, Router} from '@angular/router';
import {BrowserScriptType, Kind, Role, robotsPolicies, RobotsPolicy} from '../../../shared/models';
import {
  configQueryFromParamMap,
  equalConfigCountQuery,
  equalConfigQuery,
  parseConfigSearchTerm,
  serializeConfigSearchTerm
} from './query';

describe('configuration query route parsing', () => {
  it('parses defaults and repeated parameters atomically', () => {
    const query = configQueryFromParamMap(Kind.SEED, convertToParamMap({
      entity_id: 'entity',
      crawl_job_id: ['job-1', 'job-2'],
      disabled: 'false',
      sort: 'name:desc',
      s: '50',
      p: '2',
    }));

    expect(query).toEqual(expect.objectContaining({
      kind: Kind.SEED,
      entityId: 'entity',
      crawlJobIdList: ['job-1', 'job-2'],
      disabled: false,
      browserScriptType: null,
      active: 'name',
      direction: 'desc',
    }));
    expect('pageSize' in query).toBe(false);
    expect('pageIndex' in query).toBe(false);
  });

  it('round-trips all three entity filters through Angular routing and compares them separately', () => {
    TestBed.configureTestingModule({providers: [provideRouter([])]});
    const router = TestBed.inject(Router);
    const queries = [null, '', 'entity-1'].map(entityId => {
      const tree = router.createUrlTree(['/config/seed'], {queryParams: {entity_id: entityId}});
      const url = router.serializeUrl(tree);
      expect(url).toBe(entityId === null ? '/config/seed' : `/config/seed?entity_id=${entityId}`);
      const query = configQueryFromParamMap(Kind.SEED, router.parseUrl(url).queryParamMap);
      expect(query.entityId).toBe(entityId);
      return query;
    });
    for (const previous of queries) {
      for (const current of queries) {
        expect(equalConfigQuery(previous, current)).toBe(previous === current);
        expect(equalConfigCountQuery(previous, current)).toBe(previous === current);
      }
    }
  });

  it('ignores legacy paging parameters and invalid sorting', () => {
    const query = configQueryFromParamMap(Kind.CRAWLJOB, convertToParamMap({
      sort: 'name',
      s: 'invalid',
      p: 'invalid',
    }));

    expect(query.active).toBe('');
    expect(query.direction).toBe('');
    expect('pageSize' in query).toBe(false);
    expect('pageIndex' in query).toBe(false);
    expect(query.disabled).toBeNull();
  });

  it('ignores unrelated parameters and repeated-value order for equality', () => {
    const previous = configQueryFromParamMap(Kind.SEED, convertToParamMap({
      crawl_job_id: ['job-1', 'job-2'],
      unrelated: 'first',
    }));
    const current = configQueryFromParamMap(Kind.SEED, convertToParamMap({
      crawl_job_id: ['job-2', 'job-1'],
      unrelated: 'second',
    }));

    expect(equalConfigQuery(previous, current)).toBe(true);
  });

  it('parses operational BrowserScript types and rejects undefined or invalid values', () => {
    expect(configQueryFromParamMap(Kind.BROWSERSCRIPT, convertToParamMap({
      script_type: BrowserScriptType.ON_LOAD.toString(),
    })).browserScriptType).toBe(BrowserScriptType.ON_LOAD);

    for (const scriptType of ['', 'invalid', '2', '99', BrowserScriptType.UNDEFINED.toString()]) {
      expect(configQueryFromParamMap(Kind.BROWSERSCRIPT, convertToParamMap({
        script_type: scriptType,
      })).browserScriptType).toBeNull();
    }
  });

  it('treats BrowserScript type changes as new result and count queries', () => {
    const unfiltered = configQueryFromParamMap(Kind.BROWSERSCRIPT, convertToParamMap({}));
    const filtered = configQueryFromParamMap(Kind.BROWSERSCRIPT, convertToParamMap({
      script_type: BrowserScriptType.SCOPE_CHECK.toString(),
    }));

    expect(equalConfigQuery(unfiltered, filtered)).toBe(false);
    expect(equalConfigCountQuery(unfiltered, filtered)).toBe(false);
  });

  it.each(robotsPolicies)('parses robots_policy value %s', policy => {
    expect(configQueryFromParamMap(Kind.POLITENESSCONFIG, convertToParamMap({
      robots_policy: policy.toString(),
    })).robotsPolicy).toBe(policy);
  });

  it('rejects invalid robots_policy values and treats policy changes as result and count changes', () => {
    for (const value of ['', 'invalid', '-1', '7', '1.5']) {
      expect(configQueryFromParamMap(Kind.POLITENESSCONFIG, convertToParamMap({
        robots_policy: value,
      })).robotsPolicy).toBeNull();
    }
    const unfiltered = configQueryFromParamMap(Kind.POLITENESSCONFIG, convertToParamMap({}));
    const filtered = {...unfiltered, robotsPolicy: RobotsPolicy.IGNORE_ROBOTS};
    expect(equalConfigQuery(unfiltered, filtered)).toBe(false);
    expect(equalConfigCountQuery(unfiltered, filtered)).toBe(false);
  });

  it('parses valid role filters and rejects invalid role values', () => {
    expect(configQueryFromParamMap(Kind.ROLEMAPPING, convertToParamMap({
      role: Role.CURATOR.toString(),
    })).role).toBe(Role.CURATOR);

    for (const value of ['', 'invalid', '-1', '8', '1.5']) {
      expect(configQueryFromParamMap(Kind.ROLEMAPPING, convertToParamMap({role: value})).role).toBeNull();
    }
  });

  it('parses and serializes label searches without losing selector colons', () => {
    const parsed = parseConfigSearchTerm('example label:owner:archive:2026');

    expect(parsed).toEqual({
      name: 'example',
      label: {
        selector: 'owner:archive:2026',
        key: 'owner',
        value: 'archive:2026',
        structured: true,
      },
    });
    expect(serializeConfigSearchTerm(parsed.name, parsed.label)).toBe('example label:owner:archive:2026');
  });

  it('keeps ordinary and incomplete label expressions as editable text', () => {
    expect(parseConfigSearchTerm('ordinary')).toEqual({name: 'ordinary', label: null});
    expect(parseConfigSearchTerm('label:')).toEqual({name: 'label:', label: null});
    expect(serializeConfigSearchTerm(' ordinary ', null)).toBe(' ordinary ');
  });
});

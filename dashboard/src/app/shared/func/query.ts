import {BrowserScriptType, Kind, Role, RobotsPolicy} from '../models/config';
import {SortDirection} from '@angular/material/sort';

export interface Sort {
  active: string;
  direction: SortDirection;
}

export interface Watch {
  watch: boolean;
}

export interface Detail extends Watch {
  id: string;
}

export interface State {
  state: number;
}

export interface ConfigQuery extends Sort {
  kind: Kind;
  /** null includes all seeds, '' selects unassigned seeds, otherwise select seeds directly assigned to that entity. */
  entityId: string | null;
  scheduleId: string;
  crawlConfigId: string;
  collectionId: string;
  browserConfigId: string;
  politenessId: string;
  disabled: boolean | null;
  browserScriptType: BrowserScriptType | null;
  robotsPolicy: RobotsPolicy | null;
  role: Role | null;
  crawlJobIdList: string[];
  scriptIdList: string[];
  term: string;
}

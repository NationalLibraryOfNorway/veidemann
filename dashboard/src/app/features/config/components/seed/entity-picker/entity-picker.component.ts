import {ChangeDetectionStrategy, Component, inject, input, output} from '@angular/core';
import {FormControl, ReactiveFormsModule} from '@angular/forms';
import {MatFormFieldModule} from '@angular/material/form-field';
import {MatInput} from '@angular/material/input';
import {MatProgressBar} from '@angular/material/progress-bar';
import {MatListModule} from '@angular/material/list';
import {MatButtonModule} from '@angular/material/button';
import {MatIcon} from '@angular/material/icon';
import {takeUntilDestroyed, toSignal} from '@angular/core/rxjs-interop';
import {catchError, map, of, startWith, switchMap, timer, toArray} from 'rxjs';

import {ConfigQuery} from '../../../../../shared/func';
import {ConfigObject, Kind} from '../../../../../shared/models';
import {ConfigService} from '../../../../../shared/services';

@Component({
  selector: 'app-entity-picker',
  templateUrl: './entity-picker.component.html',
  styleUrl: './entity-picker.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [MatButtonModule, MatFormFieldModule, MatIcon, MatInput, MatListModule, MatProgressBar, ReactiveFormsModule],
})
export class EntityPickerComponent {
  private readonly configService = inject(ConfigService);
  readonly excludeId = input<string>();
  readonly selection = output<ConfigObject | null>();
  readonly search = new FormControl('', {nonNullable: true});

  // Cancel the old request immediately, including during the debounce interval.
  readonly results = toSignal(this.search.valueChanges.pipe(
    startWith(''),
    switchMap(term => timer(250).pipe(
      switchMap(() => this.configService.search(this.entityQuery(term.trim()), {offset: 0, pageSize: 50})),
      toArray(),
      // ConfigApiService reports a failed stream by emitting null.
      map(rows => rows.includes(null) ? null : rows.filter(row => row.id !== this.excludeId())),
      catchError(() => of(null)),
      startWith(undefined),
    )),
  ));

  constructor() {
    this.search.valueChanges.pipe(takeUntilDestroyed()).subscribe(() => this.selection.emit(null));
  }

  private entityQuery(term: string): ConfigQuery {
    return {
      kind: Kind.CRAWLENTITY,
      entityId: null,
      scheduleId: null,
      crawlConfigId: null,
      collectionId: null,
      browserConfigId: null,
      politenessId: null,
      disabled: null,
      browserScriptType: null,
      robotsPolicy: null,
      role: null,
      crawlJobIdList: [],
      scriptIdList: [],
      term: term || null,
      active: 'name',
      direction: 'asc',
    };
  }
}

import {AsyncPipe} from '@angular/common';
import {ChangeDetectionStrategy, Component, inject} from '@angular/core';
import {FormControl, FormsModule, ReactiveFormsModule} from '@angular/forms';
import {MAT_DIALOG_DATA, MatDialogModule} from '@angular/material/dialog';
import {MatButtonModule} from '@angular/material/button';
import {MatSelectModule} from '@angular/material/select';
import {MatInputModule} from '@angular/material/input';
import {debounceTime, distinctUntilChanged, filter, startWith, switchMap, toArray} from 'rxjs';
import {ConfigApiService} from '../../../../core';
import {Kind} from '../../../../shared/models';
import {createListRequest} from '../../func/query';

export interface Assignment {
  entityId: string;
  jobIds: string[];
}

@Component({
  selector: 'app-create-seeds-dialog',
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [AsyncPipe, FormsModule, ReactiveFormsModule, MatDialogModule, MatButtonModule, MatSelectModule, MatInputModule],
  template: `
    <h2 mat-dialog-title i18n>Create seeds ({{count}})</h2>
    <mat-dialog-content>
      <p i18n>Choose optional assignments for all selected seeds. Each site gets a new seed, even when its hostname is already configured. Saving does not start a crawl.</p>
      <mat-form-field>
        <mat-label i18n>Find an entity</mat-label>
        <input matInput [formControl]="search" (input)="assignment.entityId = ''">
      </mat-form-field>
      <mat-form-field>
        <mat-label i18n>Entity</mat-label>
        <mat-select [(ngModel)]="assignment.entityId">
          <mat-option value="" i18n>Unassigned</mat-option>
          @for (entity of entities | async; track entity.id) {
            <mat-option [value]="entity.id">{{entity.meta.name}} · {{entity.id}}</mat-option>
          }
        </mat-select>
      </mat-form-field>
      <mat-form-field>
        <mat-label i18n>Crawl jobs</mat-label>
        <mat-select multiple [(ngModel)]="assignment.jobIds">
          @for (job of jobs | async; track job.id) {
            <mat-option [value]="job.id">{{job.meta.name}}</mat-option>
          }
        </mat-select>
      </mat-form-field>
    </mat-dialog-content>
    <mat-dialog-actions align="end">
      <button mat-button mat-dialog-close i18n>Cancel</button>
      <button mat-flat-button [mat-dialog-close]="assignment" i18n>Create</button>
    </mat-dialog-actions>
  `,
  styles: ['mat-form-field {display:block}'],
})
export class CreateSeedsDialogComponent {
  readonly count = inject<number>(MAT_DIALOG_DATA);
  private readonly config = inject(ConfigApiService);
  readonly assignment: Assignment = {entityId: '', jobIds: []};
  readonly search = new FormControl('', {nonNullable: true});
  readonly jobs = this.config.list(createListRequest(Kind.CRAWLJOB)).pipe(filter(Boolean), toArray());
  readonly entities = this.search.valueChanges.pipe(
    startWith(''), debounceTime(250), distinctUntilChanged(),
    switchMap(term => {
      const request = createListRequest(Kind.CRAWLENTITY);
      request.pageSize = 50;
      request.nameRegex = term.trim().replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
      return this.config.list(request).pipe(filter(Boolean), toArray());
    }),
  );
}

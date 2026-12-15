import {DatePipe} from '@angular/common';
import {ChangeDetectionStrategy, Component, inject, signal} from '@angular/core';
import {FormsModule} from '@angular/forms';
import {MatButtonModule} from '@angular/material/button';
import {MatCheckboxModule} from '@angular/material/checkbox';
import {MatDialog} from '@angular/material/dialog';
import {MatInputModule} from '@angular/material/input';
import {RouterLink} from '@angular/router';
import {timestampDate} from '@bufbuild/protobuf/wkt';
import {ConnectError} from '@connectrpc/connect';
import {firstValueFrom} from 'rxjs';
import {ConfigObject as Discovery} from '../../../../../api/config/v1/resources_pb';
import {OosDiscovery} from '../../../../../api/config/v1/oos_seeds_pb';
import {AuthService, ConfigApiService} from '../../../../core';
import {OosSeedsApiService} from '../../../../core/api/oos-seeds-api.service';
import {ConfigObject, ConfigRef, Kind, Label, Meta, Seed} from '../../../../shared/models/config';
import {Assignment, CreateSeedsDialogComponent} from './create-seeds-dialog.component';

@Component({
  selector: 'app-discovered',
  imports: [DatePipe, FormsModule, MatButtonModule, MatCheckboxModule, MatInputModule, RouterLink],
  templateUrl: './discovered.component.html',
  styleUrl: './discovered.component.scss',
  changeDetection: ChangeDetectionStrategy.OnPush,
})
export class DiscoveredComponent {
  private readonly api = inject(OosSeedsApiService);
  private readonly config = inject(ConfigApiService);
  private readonly dialog = inject(MatDialog);
  private readonly auth = inject(AuthService);
  readonly canCreate = this.auth.canCreate(Kind.SEED);
  readonly canDelete = this.auth.isCurator() || this.auth.isOperator() || this.auth.isAdmin();
  readonly timestampDate = timestampDate;
  readonly busy = signal(false);
  readonly message = signal('');
  readonly created = signal<ConfigObject[]>([]);
  readonly rows = signal<Discovery[]>([]);
  readonly selected = new Set<string>();
  readonly errors = new Map<string, string>();
  readonly history: OosDiscovery[] = [];
  next?: OosDiscovery;
  hostname = '';

  constructor() {
    void this.load();
  }

  async load(action: 'new' | 'next' | 'back' = 'new') {
    if (this.busy()) return;
    this.busy.set(true);
    this.message.set('');
    this.created.set([]);
    this.selected.clear();
    this.errors.clear();
    const search = action === 'new' ? this.hostname.trim() : '';
    if (action === 'new') {
      this.rows.set([]);
      this.history.length = 0;
      this.next = undefined;
    }
    try {
      const cursors = action === 'next' ? [...this.history, this.next] : this.history.slice(0, -1);
      const page = await this.api.list(cursors.at(-1), search);
      this.history.splice(0, this.history.length, ...cursors);
      this.rows.set(page.seeds);
      this.next = page.next;
      if (!page.seeds.length) {
        this.message.set(search ? $localize`No discovery for this hostname.` : $localize`No discoveries on this page.`);
      }
    } catch (error) {
      this.message.set(ConnectError.from(error).rawMessage);
    } finally {
      this.busy.set(false);
    }
  }

  toggle(rows: Discovery[], checked: boolean) {
    for (const row of rows) {
      if (checked) this.selected.add(row.id);
      else this.selected.delete(row.id);
    }
  }

  async act(action: 'create' | 'delete') {
    if (this.busy() || (action === 'create' ? !this.canCreate : !this.canDelete)) return;
    const targets = this.rows().filter(row => this.selected.has(row.id));
    if (!targets.length) return;
    this.busy.set(true);
    try {
      let completed = targets;
      if (action === 'create') {
        const assignment = await firstValueFrom(this.dialog.open<CreateSeedsDialogComponent, number, Assignment>(
          CreateSeedsDialogComponent, {data: targets.length, width: '480px'}).afterClosed());
        if (!assignment) return;
        this.created.set([]);
        completed = await this.createSeeds(targets, assignment);
        this.message.set($localize`Created ${completed.length} of ${targets.length} seeds.`);
      } else {
        if (!window.confirm($localize`Delete ${targets.length} discoveries? They can be discovered again.`)) return;
        this.created.set([]);
      }
      this.selected.clear();
      if (!completed.length) return;
      if (action === 'create') {
        // Keep confirmed saves out of the current selection even if cleanup fails.
        this.removeRows(completed);
        if (!this.canDelete) {
          this.message.update(text => text + ' ' + $localize`Discoveries retained because you lack delete permission.`);
          return;
        }
      }
      const {results} = await this.api.delete(completed);
      const skipped = results.filter(result => result.skipped).length;
      if (action === 'delete') {
        this.removeRows(completed);
        this.message.set($localize`Deleted ${results.length - skipped} discoveries. Skipped ${skipped} stale entries.`);
      } else if (skipped) {
        this.message.update(text => text + ' ' + $localize`Skipped cleanup of ${skipped} stale entries.`);
      }
    } catch (error) {
      if (action === 'create' && this.created().length) {
        this.message.update(text => text + ' ' + $localize`Cleanup failed. Refresh to check remaining discoveries. The seeds were saved.`);
      } else {
        this.message.set(ConnectError.from(error).rawMessage);
      }
    } finally {
      this.busy.set(false);
    }
  }

  private removeRows(completed: Discovery[]) {
    const ids = new Set(completed.map(row => row.id));
    this.rows.update(rows => rows.filter(row => !ids.has(row.id)));
  }

  private async createSeeds(targets: Discovery[], assignment: Assignment) {
    const created: ConfigObject[] = [];
    const completed: Discovery[] = [];
    // Save one at a time. A missing response can mean an uncertain write, so never retry here.
    for (const row of targets) {
      const draft = new ConfigObject({
        kind: Kind.SEED,
        meta: new Meta({name: row.meta.name, labelList: row.meta.label.map(Label.fromProto)}),
        seed: new Seed({
          entityRef: assignment.entityId ? new ConfigRef({kind: Kind.CRAWLENTITY, id: assignment.entityId}) : undefined,
          jobRefList: assignment.jobIds.map(id => new ConfigRef({kind: Kind.CRAWLJOB, id})),
        }),
      });
      this.errors.delete(row.id);
      const saved = await firstValueFrom(this.config.save(draft)).catch(() => null);
      if (saved?.id) {
        created.push(saved);
        completed.push(row);
        continue;
      }
      this.errors.set(row.id, $localize`Save unconfirmed. Check configured seeds before retrying.`);
    }
    this.created.set(created);
    return completed;
  }
}

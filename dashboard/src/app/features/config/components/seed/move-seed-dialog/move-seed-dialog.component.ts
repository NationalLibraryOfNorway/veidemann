import {ChangeDetectionStrategy, Component, inject} from '@angular/core';
import {MatButtonModule} from '@angular/material/button';
import {MAT_DIALOG_DATA, MatDialogModule} from '@angular/material/dialog';
import {ConfigObject, ConfigRef, Kind} from '../../../../../shared/models';
import {EntityPickerComponent} from '../entity-picker/entity-picker.component';

export interface MoveSeedDialogData {
  seed: ConfigObject;
}

export type MoveSeedDialogResult = ConfigRef;

@Component({
  selector: 'app-move-seed-dialog',
  templateUrl: './move-seed-dialog.component.html',
  styleUrls: ['./move-seed-dialog.component.scss'],
  changeDetection: ChangeDetectionStrategy.OnPush,
  imports: [EntityPickerComponent, MatButtonModule, MatDialogModule],
})
export class MoveSeedDialogComponent {
  readonly data = inject<MoveSeedDialogData>(MAT_DIALOG_DATA);
  readonly unassigned = new ConfigRef({kind: Kind.CRAWLENTITY});
  selectedEntity: ConfigObject | null = null;

  result(): MoveSeedDialogResult | null {
    return this.selectedEntity ? ConfigObject.toConfigRef(this.selectedEntity) : null;
  }
}

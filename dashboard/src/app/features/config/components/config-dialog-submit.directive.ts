import {Directive, ElementRef, inject} from '@angular/core';

@Directive({
  standalone: true,
  host: {
    '(keydown.control.enter)': 'submit($event)',
    '(keydown.meta.enter)': 'submit($event)',
  },
})
export class ConfigDialogSubmitDirective {
  private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);

  submit(event: Event): void {
    if (!(event instanceof KeyboardEvent) || event.defaultPrevented || event.isComposing) {
      return;
    }
    event.preventDefault();
    if (!event.repeat) {
      this.host.nativeElement.querySelector<HTMLButtonElement>(
        'button[aria-keyshortcuts="Control+Enter Meta+Enter"]'
      )?.click();
    }
  }
}

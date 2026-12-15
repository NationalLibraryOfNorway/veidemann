import {inject, Injectable} from '@angular/core';
import {createClient} from '@connectrpc/connect';
import {createGrpcWebTransport} from '@connectrpc/connect-web';
import {OosSeeds, OosDiscovery} from '../../../api/config/v1/oos_seeds_pb';
import {ConfigObject} from '../../../api/config/v1/resources_pb';
import {AppConfig} from '../../app.config';
import {AuthService} from '../auth';

@Injectable({providedIn: 'root'})
export class OosSeedsApiService {
  private readonly auth = inject(AuthService);
  private readonly client = createClient(OosSeeds, createGrpcWebTransport({baseUrl: inject(AppConfig).grpcWebUrl}));

  list(before?: OosDiscovery, hostname = '') {
    return this.client.list({before, hostname, pageSize: 50}, {headers: this.auth.metadata});
  }

  delete(seeds: ConfigObject[]) {
    const items = seeds.map(seed => ({id: seed.id, created: seed.meta.created}));
    return this.client.delete({items}, {headers: this.auth.metadata});
  }
}

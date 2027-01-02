import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/inference_model.dart';
import 'package:marshal_app/src/model/model_group_model.dart';

import '../support/inference.dart';

void main() {
  test('each kind of match has its words', () {
    const asked = 'ollama-cloud/deepseek-v4.1-flash:1214';
    expect(
      matchWords(
        const ModelMatch(
          model: 'opencode-go/deepseek-v4.1-flash',
          name: 'DeepSeek V4.1 Flash',
          build: '1214',
          match: 'build',
        ),
        asked,
      ),
      'Same build: the provider calls it DeepSeek V4.1 Flash 1214',
    );
    expect(
      matchWords(
        const ModelMatch(
          model: 'openscale.so/deepseek/deepseek-v4.1-flash',
          match: 'name',
        ),
        asked,
      ),
      'Same name. The provider does not say which build it is',
    );
    expect(
      matchWords(
        const ModelMatch(
          model: 'ollama-cloud/deepseek-v4.1-flash:1017',
          match: 'other',
          differs: ['1017'],
        ),
        asked,
      ),
      'Another build, 1017',
    );
    expect(
      matchWords(
        const ModelMatch(
          model: 'opencode-go/deepseek-v4.1-flash-fast',
          match: 'variant',
          differs: ['fast'],
        ),
        asked,
      ),
      'The fast version',
    );
    expect(
      matchWords(
        const ModelMatch(
          model: 'opencode-go/deepseek-v4.1-flash-fast',
          build: '1214',
          match: 'variant',
          differs: ['fast'],
        ),
        asked,
      ),
      'Build 1214, the fast version',
    );
    expect(
      matchWords(
        const ModelMatch(model: 'other/deepseek-v4.1', match: 'near'),
        asked,
      ),
      'A similar name',
    );
    // The diff is symmetric: the candidate is the plain model, not a variant.
    expect(
      matchWords(
        const ModelMatch(
          model: 'opencode-go/deepseek-v4.1-flash',
          match: 'variant',
          differs: ['fast'],
        ),
        'ollama-cloud/deepseek-v4.1-flash-fast',
      ),
      'A similar name',
    );
    // A build word in the diff that belongs to the asked model is not the
    // candidate's build.
    expect(
      matchWords(
        const ModelMatch(
          model: 'ollama-cloud/deepseek-v4.1-flash',
          match: 'other',
          differs: ['1214'],
        ),
        asked,
      ),
      'Another build',
    );
  });

  test('a provider already in the group is not suggested', () {
    const group = FactoryModelGroup(
      name: 'DeepSeek V4.1 Flash',
      models: [
        FactoryGroupModel(model: 'ollama-cloud/deepseek-v4.1-flash:1214'),
      ],
    );
    const matches = ModelMatches(
      model: 'ollama-cloud/deepseek-v4.1-flash:1214',
      matches: [
        ModelMatch(
          model: 'ollama-cloud/deepseek-v4.1-flash:1017',
          match: 'other',
          differs: ['1017'],
        ),
        ModelMatch(
          model: 'opencode-go/deepseek-v4.1-flash',
          match: 'build',
          build: '1214',
        ),
      ],
    );
    final rows = matchRows(matches, group, inferenceModels);
    expect(rows.map((r) => r.model), ['opencode-go/deepseek-v4.1-flash']);
    expect(rows.single.provider, 'Opencode Go');
    expect(rows.single.likely, isTrue);
  });

  test('a build that is not known has not moved', () {
    final base = inferenceRouting();
    final routing = InferenceRouting(
      settings: FactoryHostSettingsState(
        settings: const FactoryHostSettings(
          lanes: 2,
          modelGroups: [
            FactoryModelGroup(
              name: 'DeepSeek V4.1 Flash',
              models: [
                FactoryGroupModel(
                  model: 'ollama-cloud/deepseek-v4.1-flash',
                  build: '1214',
                ),
              ],
            ),
          ],
          providerPools: [
            FactoryProviderPool(
              name: 'builds',
              routes: [
                FactoryProviderPoolRoute(
                  model: 'ollama-cloud/deepseek-v4.1-flash',
                ),
              ],
            ),
          ],
          defaultImplementerPool: 'builds',
        ),
        slotLimit: 8,
        effective: 2,
        laneCeiling: 8,
        eTag: '"one"',
      ),
      models: inferenceModels,
      defaults: base.defaults,
    );
    final now = DateTime.utc(2026, 12, 26, 10);
    final usage = inferenceFixture(now, routing: routing);
    addTearDown(usage.dispose);
    final order = orderFixture(routing: routing);
    addTearDown(order.dispose);
    final member = order.members(order.groups.single, usage).single;
    expect(member.provider, 'Ollama Cloud');
    expect(member.movedTo, '');
    expect(member.madeWith, '');
  });
}

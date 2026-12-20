import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import 'section_model.dart';

// A section's own types reach its screens through the model, so `ui/` reads
// `model/` and never `client/` (test/boundary_test.dart).
export '../client/contract.g.dart'
    show Recipe, RecipeInput, RecipeLimits, RecipeRun, Repo;

/// The Recipes section of Automations (F7 decision 4): the built-in recipes
/// and the user's own.
///
/// A built-in recipe cannot be edited or deleted — the bridge refuses both —
/// so the section offers copying it under a new name instead, and the model
/// never puts a built-in through a save.
class RecipesModel extends SectionModel<Recipe> {
  RecipesModel(BridgeClient bridge, {List<String> projects = const []})
    : _bridge = bridge,
      _projects = List.unmodifiable(projects),
      _fixture = null,
      _repos = const [];

  /// A section with rows and no bridge, for the gallery and the screens the
  /// enforcement tests pump. A write on it says so rather than pretending.
  RecipesModel.fixture(
    List<Recipe> rows, {
    List<String> projects = const [],
    List<Repo> repos = const [],
  }) : _bridge = null,
       _projects = List.unmodifiable(projects),
       _fixture = rows,
       _repos = List.unmodifiable(repos);

  /// A fresh user recipe with nothing typed: the form a "New recipe" opens.
  static Recipe blank() => const Recipe(
    name: '',
    kind: 'prompt',
    mode: 'act',
    prompt: '',
    output: 'none',
  );

  final BridgeClient? _bridge;
  final List<Recipe>? _fixture;
  List<String> _projects;
  List<Repo> _repos;

  /// Whether the open detail started as a new recipe. Snapshot at open so
  /// typing a name an existing recipe holds never flips the form out of create
  /// mode mid-keystroke.
  bool _creatingItem = false;

  /// The host's projects a recipe can run in.
  List<String> get projects => _projects;

  /// The host's registered repositories a recipe can run in.
  List<Repo> get repos => _repos;

  /// The host's projects are now [next]. An open detail lists them at once.
  void setProjects(List<String> next) {
    if (listEquals(next, _projects)) return;
    _projects = List.unmodifiable(next);
    notifyListeners();
  }

  @override
  Future<List<Recipe>> fetch() async {
    if (_fixture != null) return _fixture;
    final bridge = _requireBridge();
    try {
      _repos = List.unmodifiable(await bridge.repos());
    } catch (_) {
      // A repos endpoint that cannot be read never blocks the recipes.
      _repos = const [];
    }
    return bridge.recipes();
  }

  @override
  Object keyOf(Recipe recipe) => recipe.name;

  @override
  bool isNew(Recipe recipe) => !items.any((held) => held.name == recipe.name);

  @override
  void edit(Recipe item) {
    _creatingItem = isNew(item);
    super.edit(item);
  }

  @override
  Future<void> save() async {
    await super.save();
    if (saveState == SaveState.clean) _creatingItem = false;
  }

  @override
  void cancel() {
    _creatingItem = false;
    super.cancel();
  }

  @override
  Future<Recipe> persist(Recipe recipe) {
    if (recipe.builtin ?? false) {
      throw StateError('a built-in recipe is copy only');
    }
    if (recipe.name.trim().isEmpty) {
      throw const FormatException('A recipe needs a name.');
    }
    if (_creatingItem && items.any((held) => held.name == recipe.name)) {
      throw FormatException(
        'A recipe named "${recipe.name}" already exists.',
      );
    }
    return _requireBridge().saveRecipe(recipe);
  }

  /// POST /api/recipes/{name}/copy: stores [recipe] under [name] and adds the
  /// copy to the list. The copy is the user's, so it can be edited.
  Future<Recipe> copy(Recipe recipe, String name) async {
    final copied = await _requireBridge().copyRecipe(recipe.name, name);
    store(copied);
    return copied;
  }

  /// DELETE /api/recipes/{name}, then drop the row.
  Future<void> delete(Recipe recipe) async {
    await _requireBridge().deleteRecipe(recipe.name);
    removed(recipe);
  }

  /// POST /api/recipes/{name}/run: starts it on [project], or on the
  /// registered repository [repoID] at [ref], with the value of each
  /// placeholder [inputs] names. Answers the spawned agent's id.
  Future<String> run(
    Recipe recipe, {
    String project = '',
    String repoID = '',
    String ref = '',
    Map<String, String> inputs = const {},
  }) => _requireBridge().runRecipe(
    recipe.name,
    RecipeRun(
      project: project,
      repoID: repoID,
      ref: ref,
      inputs: inputs,
    ),
  );

  BridgeClient _requireBridge() {
    final bridge = _bridge;
    if (bridge == null) {
      throw StateError('a fixture section has no bridge');
    }
    return bridge;
  }
}

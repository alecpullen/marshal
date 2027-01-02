/// The kit: everything a screen under `lib/src/ui/` is built from
/// (design-system.md §5), in one import.
///
/// A screen imports this and nothing from Material or Cupertino
/// (`test/boundary_test.dart`, `test/design_rules_test.dart`). It brings:
///
/// - the components of §5, one file each;
/// - the supporting pieces they share: `EmberApp`, the root; `Tip`, the one
///   tooltip; the §6 vocabulary (`Status`, `ThreadKind`, `CheckState`,
///   `Check`) and `Glyphs`, the one icon set;
/// - the tokens;
/// - Flutter's widgets layer, without the pieces a screen would only use to
///   style something by hand — decorations, borders, radii, text styles,
///   bare containers and boxes that paint. Those belong to the kit; a screen
///   that needs one has found a gap in the kit (§10).
library;

export 'alert_card.dart';
export 'attention_line.dart';

export 'package:flutter/widgets.dart'
    hide
        Border,
        BorderRadius,
        BorderSide,
        BoxDecoration,
        BoxShadow,
        ColoredBox,
        Container,
        DecoratedBox,
        DefaultTextStyle,
        Radius,
        ShapeDecoration,
        TextStyle;

export '../tokens.dart';
export 'account_row.dart';
export 'action_bar.dart';
export 'activity_row.dart';
export 'announcer.dart';
export 'ask_card.dart';
export 'box.dart';
export 'brand_mark.dart';
export 'code_display.dart';
export 'btn.dart';
export 'chart.dart';
export 'check_strip.dart';
export 'choice_row.dart';
export 'command_palette.dart';
export 'composer.dart';
export 'cut_text.dart';
export 'dag_canvas.dart';
export 'detail_pane.dart';
export 'diff_view.dart';
export 'document_panel.dart';
export 'dot.dart';
export 'ember_app.dart';
export 'fact_list.dart';
export 'field.dart';
export 'finding_row.dart';
export 'fit_row.dart';
export 'gate_list.dart';
export 'gauge_button.dart';
export 'group_card.dart';
export 'inference_panel.dart';
export 'hairline.dart';
export 'hover_menu.dart';
export 'icon_btn.dart';
export 'kit_table.dart';
export 'label.dart';
export 'link_actions.dart';
export 'large_title.dart';
export 'lanes.dart';
export 'live_row.dart';
export 'menu.dart';
export 'new_button.dart';
export 'meter.dart';
export 'motion.dart';
export 'narration.dart';
export 'nav_panel.dart';
export 'nav_row.dart';
export 'notice.dart';
export 'option_list.dart';
export 'order_list.dart';
export 'output_block.dart';
export 'page_bar.dart';
export 'page_body.dart';
export 'peek.dart';
export 'picture_pair.dart';
export 'phase_bar.dart';
export 'pick_row.dart';
export 'pill.dart';
export 'plan_checklist.dart';
export 'plans_card.dart';
export 'pr_card.dart';
export 'progress_lines.dart';
export 'property_list.dart';
export 'provider_block.dart';
export 'rank_drag.dart';
export 'ranked_list.dart';
export 'row_motion.dart';
export 'rows.dart';
export 'running_bar.dart';
export 'search_button.dart';
export 'segmented.dart';
export 'segments.dart';
export 'share_list.dart';
export 'share_week.dart';
export 'sheet.dart';
export 'spark.dart';
export 'split_btn.dart';
export 'split_frame.dart';
export 'stage_marker.dart';
export 'stage_strip.dart';
export 'state_message.dart';
export 'status_line.dart';
export 'studio_bar.dart';
export 'step_header.dart';
export 'suggestion_menu.dart';
export 'swipe_row.dart';
export 'surface.dart';
export 'tab_bar_bottom.dart';
export 'tabs.dart';
export 'talk_row.dart';
export 'task_card.dart';
export 'task_graph.dart';
export 'thinking.dart';
export 'thread_row.dart';
export 'tick_row.dart';
export 'toggle.dart';
export 'time_track.dart';
export 'tip.dart';
export 'tool_row.dart';
export 'top_bar.dart';
export 'triage_deck.dart';
export 'tui_attach_btn.dart';
export 'turn_prompt.dart';
export 'vocabulary.dart';
export 'watch_box.dart';
export 'why_block.dart';
export 'work_line.dart';
export 'worker_rack.dart';
export 'work_row.dart';
export 'worker_line.dart';

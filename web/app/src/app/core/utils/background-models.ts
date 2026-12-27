import { Model } from '../models/model.model';
import { UtilityModels, UtilityRoleModel } from '../models/utility-model.model';
import { isConnectionGroup } from '../../features/chat/helpers/model-picker.helpers';

/** A background-model select's value for a role switched off. */
export const OFF_VALUE = 'off';

/** How a model is named in a background-model select: with its connection, for a connection's model. */
export function backgroundModelLabel(model: Model): string {
  return isConnectionGroup(model) && model.connection_name ? `${model.display_name} · ${model.connection_name}` : model.display_name;
}

/** Whether the account may choose any background model: every one it can use, or those the server offers. */
export function canChooseBackgroundModels(utility: UtilityModels | null): boolean {
  return !!utility && (utility.accounts_choose || !!utility.offered_model_ids);
}

/** The models the account may choose for background work, among those it can chat with. */
export function choosableBackgroundModels(models: readonly Model[], utility: UtilityModels | null): readonly Model[] {
  const offered = utility?.offered_model_ids;
  return offered ? models.filter(m => offered.includes(m.id)) : models;
}

/**
 * Whether a role has nothing chosen at any scope, so its work doesn't run. A role switched off has
 * a choice (Off), so it isn't "not set".
 */
export function roleNotSet(role: UtilityRoleModel): boolean {
  return !role.account && !role.deployment;
}

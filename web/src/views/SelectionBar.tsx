import { clearSelection, useSelection } from "../selection";

/** How many works are chosen, including those on other pages of the list. */
export function SelectionBar() {
  const { size } = useSelection();
  return (
    <div class={size ? "selection-bar" : undefined}>
      <span role="status">{size > 0 && `${size.toLocaleString()} 件を選択中`}</span>
      {size > 0 && (
        <button type="button" onClick={clearSelection}>
          選択を解除
        </button>
      )}
    </div>
  );
}

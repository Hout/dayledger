// latest hands out checks for overlapping requests: a check says whether its
// request is still the newest, so that an older answer can be dropped.
export function latest() {
  let newest = 0;
  return () => {
    const mine = ++newest;
    return () => mine === newest;
  };
}

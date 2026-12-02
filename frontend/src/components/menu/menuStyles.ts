const menuItemBase =
  "flex h-8 w-full items-center gap-2 whitespace-nowrap rounded-lg px-2 text-start text-[0.8125rem] font-normal leading-normal cursor-pointer transition-colors";

export const menuItemClass = `${menuItemBase} text-primary hover:bg-hover disabled:cursor-not-allowed disabled:opacity-50 disabled:hover:bg-transparent`;

export { menuItemBase };

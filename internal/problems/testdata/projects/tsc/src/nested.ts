interface Source {
  x: { y: number };
}

const source: Source = { x: { y: 1 } };

export const target: { x: { y: string } } = source;

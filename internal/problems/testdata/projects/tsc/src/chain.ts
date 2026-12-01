interface Config {
  server: {
    port: number;
    host: string;
  };
}

export const config: Config = {
  server: {
    port: "8080",
    host: "localhost",
  },
};
